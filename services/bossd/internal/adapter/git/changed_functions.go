package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/recurser/bossd/internal/samecode"
)

const (
	// maxFunctionFiles is how many files a change may touch and still be
	// compared. A sweep over more shares a function with everything.
	maxFunctionFiles = 200
	// maxFunctionFileSize skips generated and bundled files.
	maxFunctionFileSize = 1 << 20
)

// hunkLines is the old side of a hunk header, "@@ -12,3 +12,4 @@".
var hunkLines = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? `)

// OwnWork returns what branch changes since it left base, committed or not.
func (m *Manager) OwnWork(ctx context.Context, worktreePath, branch, base string) (samecode.Work, error) {
	out, err := runGit(ctx, worktreePath, "log", "-1", "--format=%ct", "HEAD")
	if err != nil {
		return samecode.Work{}, fmt.Errorf("read the last commit: %w", err)
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return samecode.Work{}, fmt.Errorf("read the last commit's time: %w", err)
	}
	functions, err := m.changedFunctions(ctx, worktreePath, branch, base)
	return samecode.Work{Functions: functions, CommittedAt: time.Unix(seconds, 0)}, err
}

func (m *Manager) changedFunctions(ctx context.Context, worktreePath, branch, base string) ([]samecode.Function, error) {
	start, err := m.ownStart(ctx, worktreePath, branch, base, "HEAD")
	if err != nil {
		return nil, err
	}
	// --no-optional-locks: the agent may be running git in here.
	diff, err := m.runGitBytes(ctx, worktreePath, nil, "--no-optional-locks", "-c", "core.quotePath=false", "diff", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--diff-filter=MD", "--src-prefix=a/", start, "--")
	if err != nil {
		return nil, fmt.Errorf("read the change: %w", err)
	}
	files := changedSpans(diff)
	if len(files) > maxFunctionFiles {
		return nil, nil
	}
	var changed []samecode.Function
	for _, file := range files {
		content, err := m.runGitBytes(ctx, worktreePath, nil, "cat-file", "blob", start+":"+file.name)
		if err != nil {
			if exit, ok := errors.AsType[*exec.ExitError](err); ok && ctx.Err() == nil {
				m.logger.Debug().Int("exit", exit.ExitCode()).Str("file", file.name).Msg("compare functions: file not read")
				continue
			}
			return nil, fmt.Errorf("read %s: %w", file.name, err)
		}
		if len(content) <= maxFunctionFileSize {
			changed = append(changed, samecode.Changed(file.name, string(content), file.spans)...)
		}
	}
	return changed, nil
}

type changedFile struct {
	name  string
	spans []samecode.Span
}

// changedSpans reads the changed lines of each file worth comparing from a diff
// without context lines.
func changedSpans(diff []byte) []changedFile {
	var files []changedFile
	isHeader, isCompared := false, false
	for line := range bytes.Lines(diff) {
		if bytes.HasPrefix(line, []byte("diff --git ")) {
			isHeader, isCompared = true, false
			continue
		}
		// A removed line can look like a header; those come before any hunk.
		if name, ok := bytes.CutPrefix(line, []byte("--- a/")); ok && isHeader {
			file := strings.TrimRight(string(name), "\t\n")
			if isCompared = samecode.CanCompare(file); isCompared {
				files = append(files, changedFile{name: file})
			}
			continue
		}
		m := hunkLines.FindSubmatch(line)
		if m == nil {
			continue
		}
		isHeader = false
		if !isCompared {
			continue
		}
		span := samecode.Span{Count: 1}
		span.Start, _ = strconv.Atoi(string(m[1]))
		if len(m[2]) > 0 {
			span.Count, _ = strconv.Atoi(string(m[2]))
		}
		last := &files[len(files)-1]
		last.spans = append(last.spans, span)
	}
	return files
}
