package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/recurser/bossalib/contract/plugin/agentsession"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
)

// grokStore reads grok's own files under $GROK_HOME (~/.grok). Each session is
// a folder, sessions/<encoded directory>/<session id>, holding updates.jsonl
// (the conversation) and summary.json. Every read is best effort: a missing or
// malformed file answers "unknown".
type grokStore struct {
	root string
	// dirs remembers where a session was found: its id names one folder for
	// good, and finding it lists every directory grok was ever used in.
	dirs *sync.Map
}

const (
	transcriptFile = "updates.jsonl"
	summaryFile    = "summary.json"
	planFile       = "plan.md"
)

func newGrokStore() grokStore {
	root := os.Getenv("GROK_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return grokStore{dirs: &sync.Map{}}
		}
		root = filepath.Join(home, ".grok")
	}
	return grokStore{root: root, dirs: &sync.Map{}}
}

// sessionDir finds a session's folder. Only a canonical UUID is looked up, so
// an id can never steer a path outside the store.
func (s grokStore) sessionDir(id string) (string, bool) {
	if s.root == "" || !agentsession.IsCanonicalUUID(id) {
		return "", false
	}
	if known, ok := s.dirs.Load(id); ok {
		dir, _ := known.(string)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, true
		}
		s.dirs.Delete(id)
	}
	projects, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	if err != nil {
		return "", false
	}
	for _, project := range projects {
		dir := filepath.Join(s.root, "sessions", project.Name(), id)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			s.dirs.Store(id, dir)
			return dir, true
		}
	}
	return "", false
}

func (s grokStore) sessionExists(id string) bool {
	_, ok := s.sessionDir(id)
	return ok
}

func (s grokStore) transcriptPath(id string) (string, bool) {
	dir, ok := s.sessionDir(id)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, transcriptFile), true
}

type sessionSummary struct {
	Info struct {
		Cwd string `json:"cwd"`
	} `json:"info"`
	GeneratedTitle string `json:"generated_title"`
	// TitleIsManual is set once the user renames the session with /rename.
	TitleIsManual bool   `json:"title_is_manual"`
	LastActiveAt  string `json:"last_active_at"`
}

func (s grokStore) summary(id string) sessionSummary {
	dir, ok := s.sessionDir(id)
	if !ok {
		return sessionSummary{}
	}
	return readSummary(dir)
}

func readSummary(dir string) sessionSummary {
	var summary sessionSummary
	data, err := os.ReadFile(filepath.Join(filepath.Clean(dir), summaryFile))
	if err != nil || json.Unmarshal(data, &summary) != nil {
		return sessionSummary{}
	}
	return summary
}

// recentWorkDirs adds each directory grok has sessions in to c. The folder name
// encodes the directory but shortens a long one, so the path comes from the
// newest session's summary. It reports whether cancellation left some unread.
func (s grokStore) recentWorkDirs(ctx context.Context, c *workdirs.Collector) bool {
	projects, err := os.ReadDir(filepath.Join(s.root, "sessions"))
	if s.root == "" || err != nil {
		return false
	}
	for _, project := range projects {
		if ctx.Err() != nil {
			return true
		}
		dir := filepath.Join(s.root, "sessions", project.Name())
		if newest, at, count := newestSession(dir); count > 0 {
			c.Add(readSummary(newest).Info.Cwd, at, count)
		}
	}
	return false
}

func newestSession(projectDir string) (newest string, at time.Time, count int) {
	sessions, err := os.ReadDir(projectDir)
	if err != nil {
		return "", time.Time{}, 0
	}
	for _, session := range sessions {
		if !agentsession.IsCanonicalUUID(session.Name()) {
			continue
		}
		dir := filepath.Join(projectDir, session.Name())
		info, err := os.Stat(filepath.Join(dir, summaryFile))
		if err != nil {
			continue
		}
		count++
		if info.ModTime().After(at) {
			newest, at = dir, info.ModTime()
		}
	}
	return newest, at, count
}
