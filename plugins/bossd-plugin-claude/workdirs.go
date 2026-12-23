package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	"github.com/recurser/bossalib/contract/plugin/jsonlscan"
	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	// claudeWorkDirMaxProjects caps how many project directories one scan lists.
	claudeWorkDirMaxProjects = 5000
	// claudeWorkDirMaxRecords caps the records read from one transcript while
	// looking for the session's cwd.
	claudeWorkDirMaxRecords = 200
	// claudeWorkDirMaxTranscripts caps the transcripts tried per project
	// directory, newest first, before the directory is skipped.
	claudeWorkDirMaxTranscripts = 3
)

// ListRecentWorkDirs reports the directories Claude Code sessions ran in,
// newest first, from ~/.claude/projects. The project key folds the cwd
// lossily, so each directory's real path comes from its transcripts.
func (s *Server) ListRecentWorkDirs(ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) (*bossanovav1.ListRecentWorkDirsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, sharedplugin.AgentWorkDirScanTimeout)
	defer cancel()
	limit := workdirs.Limit(req.GetMaxCount())
	collector := workdirs.NewCollector(req.GetExcludedPathPrefixes())
	root, err := claudeProjectsRoot()
	if err != nil {
		return collector.Response(limit, false), nil
	}
	truncated := scanClaudeWorkDirs(ctx, root, collector, limit)
	resp := collector.Response(limit, truncated)
	s.logger.Debug().Int("work_dirs", len(resp.GetWorkDirs())).Bool("truncated", resp.GetIsTruncated()).Msg("listed recent claude work dirs")
	return resp, nil
}

func claudeProjectsRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "projects"), nil
}

type claudeTranscriptFile struct {
	path    string
	modTime time.Time
}

type claudeProjectDir struct {
	newest      time.Time
	transcripts []claudeTranscriptFile
}

func scanClaudeWorkDirs(ctx context.Context, root string, c *workdirs.Collector, limit int) bool {
	projects, truncated := listClaudeProjects(ctx, root, excludedProjectKeys(c))
	for _, p := range projects {
		if c.Len() >= limit || ctx.Err() != nil {
			return true
		}
		cwd := claudeTranscriptCwd(ctx, p.transcripts)
		if cwd == "" || c.Excluded(cwd) {
			continue
		}
		c.Add(cwd, p.newest, len(p.transcripts))
	}
	return truncated || ctx.Err() != nil
}

func excludedProjectKeys(c *workdirs.Collector) []string {
	prefixes := c.ExcludedPrefixes()
	keys := make([]string, 0, len(prefixes))
	for _, p := range prefixes {
		keys = append(keys, claudetranscript.ProjectKey(p))
	}
	return keys
}

// skipProjectKey prefilters a folder whose key folds from a path under an
// excluded prefix. The fold is lossy, so the cwd read from the transcript is
// still checked against the real prefixes afterwards.
func skipProjectKey(key string, excludedKeys []string) bool {
	for _, k := range excludedKeys {
		if key == k || strings.HasPrefix(key, k+"-") {
			return true
		}
	}
	return false
}

func listClaudeProjects(ctx context.Context, root string, excludedKeys []string) (projects []claudeProjectDir, truncated bool) {
	dir, err := os.Open(filepath.Clean(root))
	if err != nil {
		return nil, false
	}
	entries, err := dir.ReadDir(claudeWorkDirMaxProjects + 1)
	_ = dir.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false
	}
	if len(entries) > claudeWorkDirMaxProjects {
		entries = entries[:claudeWorkDirMaxProjects]
		truncated = true
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			truncated = true
			break
		}
		if !e.IsDir() || skipProjectKey(e.Name(), excludedKeys) {
			continue
		}
		if p, ok := readClaudeProjectDir(filepath.Join(root, e.Name())); ok {
			projects = append(projects, p)
		}
	}
	slices.SortStableFunc(projects, func(a, b claudeProjectDir) int { return b.newest.Compare(a.newest) })
	return projects, truncated
}

func readClaudeProjectDir(path string) (claudeProjectDir, bool) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return claudeProjectDir{}, false
	}
	var p claudeProjectDir
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".jsonl" {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p.transcripts = append(p.transcripts, claudeTranscriptFile{path: filepath.Join(path, e.Name()), modTime: info.ModTime()})
	}
	if len(p.transcripts) == 0 {
		return claudeProjectDir{}, false
	}
	slices.SortStableFunc(p.transcripts, func(a, b claudeTranscriptFile) int {
		return cmp.Or(b.modTime.Compare(a.modTime), strings.Compare(a.path, b.path))
	})
	p.newest = p.transcripts[0].modTime
	return p, true
}

func claudeTranscriptCwd(ctx context.Context, transcripts []claudeTranscriptFile) string {
	for i, t := range transcripts {
		if i >= claudeWorkDirMaxTranscripts || ctx.Err() != nil {
			return ""
		}
		if cwd := firstUserCwd(t.path); cwd != "" {
			return cwd
		}
	}
	return ""
}

func firstUserCwd(path string) string {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	r := jsonlscan.New(f)
	for n := 0; n < claudeWorkDirMaxRecords && r.Scan(); n++ {
		var rec struct {
			Type string `json:"type"`
			Cwd  string `json:"cwd"`
		}
		if json.Unmarshal(r.Bytes(), &rec) == nil && rec.Type == "user" && rec.Cwd != "" {
			return rec.Cwd
		}
	}
	return ""
}
