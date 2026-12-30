package credmaterialize

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// codexSessionsDirName is where Codex keeps its conversations. Everything that
// reads them (chat start, transcripts, telemetry) looks in the base home.
const codexSessionsDirName = "sessions"

// ensureCodexSessions makes the base home's sessions directory. With none to
// link, Codex would make its own in the account home. The account still signs in
// without it, so the launch goes on.
func (m *Materializer) ensureCodexSessions(baseHome string) {
	if err := os.MkdirAll(filepath.Join(baseHome, codexSessionsDirName), 0o700); err != nil {
		m.logger.Warn().Err(err).Msg("credmaterialize: could not make the base home's codex sessions directory")
	}
}

// shareCodexEntry shares the account home's conversations when name is the base
// home's sessions directory, which the caller has found safe to link at source. A
// failure leaves them where they are, and the launch goes on.
func (m *Materializer) shareCodexEntry(name, accountHome, source string) {
	if name != codexSessionsDirName {
		return
	}
	if err := shareCodexSessions(accountHome, source); err != nil {
		m.logger.Warn().Err(err).Msg("credmaterialize: could not share the account home's codex conversations")
	}
}

// isCodexDatabaseCompanion reports whether name is a -wal or -shm file. SQLite
// finds these beside the real database, through a link too. Linked next to a
// database of the account's own they belong to another one, and SQLite refuses
// to open it.
func isCodexDatabaseCompanion(name string) bool {
	return strings.HasSuffix(name, ".sqlite-wal") || strings.HasSuffix(name, ".sqlite-shm")
}

// withdrawCodexDatabaseCompanions removes the account home's links to the base
// home's companions, made before they were account-local. SQLite deletes these
// files when it closes a database, so the walk over the base home misses a link
// left dangling. A real file is the account's own and stays.
func (m *Materializer) withdrawCodexDatabaseCompanions(accountHome, canonicalBase string) {
	entries, err := os.ReadDir(accountHome)
	if err != nil {
		m.logger.Warn().Err(err).Msg("credmaterialize: could not look for linked codex database companions")
		return
	}
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink == 0 || !isCodexDatabaseCompanion(entry.Name()) {
			continue
		}
		if err := removeStaleProjection(filepath.Join(accountHome, entry.Name()), canonicalBase); err != nil {
			m.logger.Warn().Err(err).Str("entry", entry.Name()).Msg("credmaterialize: could not remove a linked codex database companion")
		}
	}
}

// shareCodexSessions moves conversations out of a sessions directory that Codex
// made in the account home, which it does when the account is used before the
// base home has any. A chat whose conversation stays in the account home never
// starts. base is the base home's directory, which the caller has found safe to
// link: the account reaches the conversations through that link from then on. A
// conversation the base home already has is never replaced: its directory is then
// left as it is.
func shareCodexSessions(accountHome, base string) error {
	own := filepath.Join(accountHome, codexSessionsDirName)
	info, err := os.Lstat(own)
	if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lstat account sessions: %w", err)
	}
	var dirs, files []string
	err = filepath.WalkDir(own, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			dirs = append(dirs, path)
		case d.Type().IsRegular():
			files = append(files, path)
		default:
			// A symlink in the base home could make its directory unsafe to link.
			return fmt.Errorf("%q is not a plain file", path)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("list account sessions: %w", err)
	}
	inBase := func(path string) string { return base + strings.TrimPrefix(path, own) }
	for _, dir := range dirs {
		if err := os.MkdirAll(inBase(dir), 0o700); err != nil {
			return fmt.Errorf("make base sessions: %w", err)
		}
	}
	for _, file := range files {
		// Link then remove, not rename: a rename would replace a file in the way.
		if err := os.Link(file, inBase(file)); err != nil {
			return fmt.Errorf("move account sessions: %w", err)
		}
		if err := os.Remove(file); err != nil {
			return fmt.Errorf("move account sessions: %w", err)
		}
	}
	for _, dir := range slices.Backward(dirs) {
		if err := os.Remove(dir); err != nil {
			return fmt.Errorf("remove emptied account sessions: %w", err)
		}
	}
	return nil
}
