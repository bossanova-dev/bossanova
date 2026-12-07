// Package skillconfig executes inline ESM scripts against the embedded
// skill-config.mjs module closure in an isolated Node subprocess whose
// environment contains only PATH and HOME.
package skillconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/recurser/bossalib/contract/plugin/skillpayload"
)

const (
	skillConfigModulePath = "skills/boss-plan/toolbox/skill-config.mjs"

	// DefaultTimeout bounds one embedded skill-config Node invocation.
	// It stays well below the daemon's unary RPC write timeout.
	DefaultTimeout = 15 * time.Second

	waitDelay      = 5 * time.Second
	maxStderrBytes = 500
)

var (
	// ErrNodeMissing reports that the node executable could not be found.
	ErrNodeMissing = errors.New("node runtime not found")
	// ErrNodeExit reports that the node subprocess exited non-zero or failed to start.
	ErrNodeExit = errors.New("node exited non-zero")
	// ErrNodeTimeout reports that the node subprocess hit its deadline or was cancelled.
	ErrNodeTimeout = errors.New("node timed out")
	// ErrEmptyOutput reports that node exited 0 without writing anything to stdout.
	ErrEmptyOutput = errors.New("node produced no output")
	// ErrBadJSON reports that node wrote output that is not a single JSON object.
	ErrBadJSON = errors.New("node produced unparseable output")
	// ErrShape reports that node returned valid JSON that does not match the expected contract.
	ErrShape = errors.New("skill-config returned an unexpected shape")
)

var (
	staticFromImportRe = regexp.MustCompile(`(?m)^[ \t]*(?:import|export)\b[\w$,*\s{}]*?\bfrom\s*(?:'(\.\.?/[^']+)'|"(\.\.?/[^"]+)")`)
	sideEffectImportRe = regexp.MustCompile(`(?m)^[ \t]*import[ \t]*(?:'(\.\.?/[^']+)'|"(\.\.?/[^"]+)")`)

	embeddedSkillConfigClosure = sync.OnceValues(func() ([]string, error) {
		return moduleClosure(skillpayload.SkillsFS, skillConfigModulePath)
	})
)

// Runner executes inline ESM scripts against the embedded skill-config module.
// The zero value looks up node on PATH, resolves HOME via os.UserHomeDir, and
// applies DefaultTimeout.
type Runner struct {
	Node    string        // node executable; empty looks up "node" on PATH
	Home    string        // HOME passed to node; empty uses os.UserHomeDir
	Timeout time.Duration // subprocess timeout; zero means DefaultTimeout
}

// moduleClosure walks static relative ESM imports starting at entry within fsys,
// returning the sorted closure of fsys paths. Any missing file or relative import
// that escapes the toolbox directory (path.Dir(entry)) returns an error.
func moduleClosure(fsys fs.FS, entry string) ([]string, error) {
	entry = path.Clean(entry)
	if !fs.ValidPath(entry) {
		return nil, fmt.Errorf("invalid module entry path %q", entry)
	}
	toolboxRoot := path.Dir(entry)
	visited := map[string]bool{entry: true}
	queue := []string{entry}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		data, err := fs.ReadFile(fsys, cur)
		if err != nil {
			return nil, fmt.Errorf("read embedded module %s: %w", cur, err)
		}
		curDir := path.Dir(cur)
		for _, spec := range staticRelativeImports(data) {
			target := path.Clean(path.Join(curDir, spec))
			if !withinToolbox(toolboxRoot, target) {
				return nil, fmt.Errorf("import %q from %s resolves outside toolbox %s (%s)", spec, cur, toolboxRoot, target)
			}
			if !visited[target] {
				visited[target] = true
				queue = append(queue, target)
			}
		}
	}

	closure := make([]string, 0, len(visited))
	for file := range visited {
		closure = append(closure, file)
	}
	slices.Sort(closure)
	return closure, nil
}

func staticRelativeImports(src []byte) []string {
	var specs []string
	for _, re := range []*regexp.Regexp{staticFromImportRe, sideEffectImportRe} {
		for _, match := range re.FindAllSubmatch(src, -1) {
			if len(match[1]) > 0 {
				specs = append(specs, string(match[1]))
			} else if len(match[2]) > 0 {
				specs = append(specs, string(match[2]))
			}
		}
	}
	return specs
}

func withinToolbox(toolboxRoot, target string) bool {
	if !fs.ValidPath(target) {
		return false
	}
	if toolboxRoot == "." {
		return target != "." && !strings.HasPrefix(target, "../")
	}
	return strings.HasPrefix(target, toolboxRoot+"/")
}

func extractClosure(fsys fs.FS, entry string, closure []string, dest string) (string, error) {
	cleanEntry := path.Clean(entry)
	toolboxRoot := path.Dir(cleanEntry)
	prefix := toolboxRoot + "/"

	for _, file := range closure {
		rel := file
		if toolboxRoot != "." {
			rel = strings.TrimPrefix(file, prefix)
		}
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return "", fmt.Errorf("read embedded %s: %w", file, err)
		}
		outPath := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
			return "", fmt.Errorf("create directory for %s: %w", rel, err)
		}
		if err := os.WriteFile(outPath, data, 0o600); err != nil {
			return "", fmt.Errorf("write %s: %w", outPath, err)
		}
	}
	entryRel := cleanEntry
	if toolboxRoot != "." {
		entryRel = strings.TrimPrefix(cleanEntry, prefix)
	}
	return filepath.Join(dest, filepath.FromSlash(entryRel)), nil
}

func (r *Runner) resolveNode() (string, error) {
	target := r.Node
	if target == "" {
		found, err := exec.LookPath("node")
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNodeMissing, err)
		}
		return found, nil
	}
	found, err := exec.LookPath(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("%w: %v", ErrNodeMissing, err)
		}
		return "", fmt.Errorf("%w: %v", ErrNodeExit, err)
	}
	return found, nil
}

func (r *Runner) resolveHome(override string) string {
	if home := strings.TrimSpace(override); home != "" {
		return home
	}
	if r.Home != "" {
		return r.Home
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func (r *Runner) run(ctx context.Context, script string, facts any, home string) ([]byte, error) {
	nodePath, err := r.resolveNode()
	if err != nil {
		return nil, err
	}
	factsJSON, err := json.Marshal(facts)
	if err != nil {
		return nil, fmt.Errorf("encode script facts: %w", err)
	}

	scratch, err := os.MkdirTemp("", "bossd-skillconfig-")
	if err != nil {
		return nil, fmt.Errorf("create scratch directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	resolved, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, fmt.Errorf("resolve scratch directory %s: %w", scratch, err)
	}
	closure, err := embeddedSkillConfigClosure()
	if err != nil {
		return nil, err
	}
	modulePath, err := extractClosure(skillpayload.SkillsFS, skillConfigModulePath, closure, resolved)
	if err != nil {
		return nil, err
	}

	fullScript := fmt.Sprintf(
		"import { pathToFileURL } from 'node:url'\n"+
			"const skillConfigURL = pathToFileURL(%s)\nconst mod = await import(skillConfigURL.href)\n"+
			"const facts = JSON.parse(%s)\n%s\n",
		jsString(modulePath),
		jsString(string(factsJSON)),
		script,
	)

	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, nodePath, "--input-type=module", "-e", fullScript)
	cmd.Dir = resolved
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = waitDelay

	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			return nil, fmt.Errorf("%w: %w%s", ErrNodeTimeout, runCtx.Err(), formatStderr(stderr.Bytes()))
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%w: %v", ErrNodeMissing, err)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("%w: exit status %d%s", ErrNodeExit, exitErr.ExitCode(), formatStderr(stderr.Bytes()))
		}
		return nil, fmt.Errorf("%w: %v%s", ErrNodeExit, err, formatStderr(stderr.Bytes()))
	}

	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: node exited 0 with empty stdout%s", ErrEmptyOutput, formatStderr(stderr.Bytes()))
	}
	return out, nil
}

// jsString renders s as a JavaScript string literal via json.Marshal so no path
// or value can escape the literal.
func jsString(s string) string {
	encoded, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

func formatStderr(b []byte) string {
	s := truncate(b)
	if s == "" {
		return ""
	}
	return ": " + s
}

func truncate(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) <= maxStderrBytes {
		return s
	}
	cut := maxStderrBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "… (truncated)"
}
