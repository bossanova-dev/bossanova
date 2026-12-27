package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/recurser/bossalib/contract/plugin/agentruntime"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
)

// agyStateDir is where agy keeps its state, under the HOME it runs with.
var agyStateDir = filepath.Join(".gemini", "antigravity-cli")

// agyStore reads agy's on-disk state under ~/.gemini/antigravity-cli, and under
// the same folder of every per-account HOME bossd runs agy with. bossd links an
// account's state to the user's own where it can, but an account home that
// already held its own folders keeps them, so a chat's conversation may be in
// either. Every read is best effort: a missing or malformed file answers
// "unknown".
type agyStore struct {
	root string
	// accountHomes holds one HOME per account. Empty reads root alone.
	accountHomes string
}

func newAgyStore() agyStore {
	s := agyStore{accountHomes: os.Getenv("BOSS_PLUGIN_account_homes_dir")}
	if home, err := os.UserHomeDir(); err == nil {
		s.root = filepath.Join(home, agyStateDir)
	}
	return s
}

// roots are the state folders to read, the user's own first. They are listed on
// every read because an account can be added while the plugin runs.
func (s agyStore) roots() []string {
	var roots []string
	if s.root != "" {
		roots = append(roots, s.root)
	}
	if s.accountHomes == "" {
		return roots
	}
	accounts, err := os.ReadDir(s.accountHomes)
	if err != nil {
		return roots
	}
	for _, account := range accounts {
		roots = append(roots, filepath.Join(s.accountHomes, account.Name(), agyStateDir))
	}
	return roots
}

// canonicalConversationID accepts only agy's lowercase UUID form, so an id can
// never steer a path outside the store.
func canonicalConversationID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

// transcriptPath is where conversation id's transcript is, or where agy would
// write it when no folder holds one yet.
func (s agyStore) transcriptPath(id string) (string, bool) {
	roots := s.roots()
	if len(roots) == 0 || !canonicalConversationID(id) {
		return "", false
	}
	relative := filepath.Join("brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	for _, root := range roots {
		if path := filepath.Join(root, relative); agentruntime.NonEmptyFile(path) {
			return path, true
		}
	}
	return filepath.Join(roots[0], relative), true
}

// lastConversations returns agy's most recent conversation for a working
// directory in each state folder. agy keys cache/last_conversations.json by the
// cwd exactly as its process saw it, which may be either spelling of a
// symlinked path.
func (s agyStore) lastConversations(workDir string) []string {
	if workDir == "" {
		return nil
	}
	spellings := []string{workDir}
	if real, err := filepath.EvalSymlinks(workDir); err == nil && real != workDir {
		spellings = append(spellings, real)
	}
	var ids []string
	for _, root := range s.roots() {
		var byDir map[string]string
		if !readJSON(filepath.Join(root, "cache", "last_conversations.json"), &byDir) {
			continue
		}
		for _, dir := range spellings {
			if id := byDir[dir]; canonicalConversationID(id) {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
				break
			}
		}
	}
	return ids
}

// recentWorkDirs adds each directory in cache/last_conversations.json to c,
// last used when its conversation's database (or, failing that, its brain
// transcript) was last written. agy keeps only the latest conversation per
// directory, so no session count is reported. It reports whether cancellation
// left directories unread.
func (s agyStore) recentWorkDirs(ctx context.Context, c *workdirs.Collector) bool {
	for _, root := range s.roots() {
		var byDir map[string]string
		if !readJSON(filepath.Join(root, "cache", "last_conversations.json"), &byDir) {
			continue
		}
		for _, dir := range slices.Sorted(maps.Keys(byDir)) {
			if ctx.Err() != nil {
				return true
			}
			if at, ok := s.conversationModTime(root, byDir[dir]); ok {
				c.Add(dir, at, 0)
			}
		}
	}
	return false
}

func (s agyStore) conversationModTime(root, id string) (time.Time, bool) {
	if !canonicalConversationID(id) {
		return time.Time{}, false
	}
	if info, err := os.Stat(filepath.Join(root, "conversations", id+".db")); err == nil {
		return info.ModTime(), true
	}
	if path, ok := s.transcriptPath(id); ok {
		if info, err := os.Stat(path); err == nil {
			return info.ModTime(), true
		}
	}
	return time.Time{}, false
}

// conversationTitle returns the title agy stored for a conversation.
func (s agyStore) conversationTitle(id string) string {
	for _, root := range s.roots() {
		var meta struct {
			Conversations map[string]struct {
				Summary struct {
					Title string `json:"Title"`
				} `json:"summary"`
			} `json:"conversations"`
		}
		if !readJSON(filepath.Join(root, "cache", "conversation_metadata.json"), &meta) {
			continue
		}
		if title := meta.Conversations[id].Summary.Title; title != "" {
			return title
		}
	}
	return ""
}

func readJSON(path string, v any) bool {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}
