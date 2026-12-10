package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"
	"github.com/recurser/bossalib/contract/plugin/workdirs"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const codexWorkDirMaxRollouts = 20000

func (s *Server) ListRecentWorkDirs(ctx context.Context, req *bossanovav1.ListRecentWorkDirsRequest) (*bossanovav1.ListRecentWorkDirsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, sharedplugin.AgentWorkDirScanTimeout)
	defer cancel()
	limit := workdirs.Limit(req.GetMaxCount())
	collector := workdirs.NewCollector(req.GetExcludedPathPrefixes())
	root, err := codexSessionsRoot()
	if err != nil {
		return collector.Response(limit, false), nil
	}
	truncated := scanCodexWorkDirs(ctx, root, collector, codexWorkDirMaxRollouts)
	resp := collector.Response(limit, truncated)
	s.logger.Debug().Int("work_dirs", len(resp.GetWorkDirs())).Bool("truncated", resp.GetIsTruncated()).Msg("listed recent codex work dirs")
	return resp, nil
}

// codexWorkDirScan walks <root>/<YYYY>/<MM>/<DD>/rollout-*.jsonl newest first.
type codexWorkDirScan struct {
	ctx         context.Context
	collector   *workdirs.Collector
	maxRollouts int
	read        int
	truncated   bool
}

func scanCodexWorkDirs(ctx context.Context, root string, c *workdirs.Collector, maxRollouts int) bool {
	scan := &codexWorkDirScan{ctx: ctx, collector: c, maxRollouts: maxRollouts}
	scan.walk(root, 0)
	return scan.truncated
}

func (s *codexWorkDirScan) walk(dir string, depth int) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	slices.Reverse(entries)
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if depth < 3 {
			if e.IsDir() && !s.walk(path, depth+1) {
				return false
			}
			continue
		}
		if e.IsDir() || !strings.HasPrefix(e.Name(), "rollout-") || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		if s.read >= s.maxRollouts || s.ctx.Err() != nil {
			s.truncated = true
			return false
		}
		s.read++
		s.addRollout(path)
	}
	return true
}

func (s *codexWorkDirScan) addRollout(path string) {
	meta, ok := readSessionMeta(path)
	if !ok || meta.CWD == "" || meta.isSubagent() || s.collector.Excluded(meta.CWD) {
		return
	}
	var at time.Time
	if info, err := os.Stat(path); err == nil {
		at = info.ModTime()
	}
	if started, err := time.Parse(time.RFC3339Nano, meta.Timestamp); err == nil && started.After(at) {
		at = started
	}
	s.collector.Add(meta.CWD, at, 1)
}
