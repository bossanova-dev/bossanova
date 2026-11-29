package trackerlabels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/ghlabel"
	"github.com/recurser/bossd/internal/adapter/verifybridge"
	"github.com/recurser/bossd/internal/domain"
)

const (
	installSkillsGap = "boss skills are not installed; run boss skills install"
	noGitHubRepoGap  = "no GitHub repository configured"

	nodeTimeout   = 30 * time.Second
	nodeWaitDelay = 5 * time.Second
	maxNodeStdout = 64 * 1024
	maxNodeStderr = 8 * 1024
)

type Seeder struct {
	getenv   func(string) string
	home     func() string
	lookPath func(string) (string, error)
	runNode  func(ctx context.Context, skillConfigPath, githubConfigPath, repoPath string) ([]byte, error)
	gh       ghlabel.Client
}

func New() *Seeder {
	return &Seeder{}
}

func (s *Seeder) Seed(ctx context.Context, repoPath string) domain.TrackerLabelReport {
	skillConfigPath, githubConfigPath, err := s.locateToolbox()
	if err != nil {
		return domain.TrackerLabelReport{Gap: err.Error()}
	}

	runner := s.runNode
	if runner == nil {
		runner = s.defaultRunNode
	}
	out, err := runner(ctx, skillConfigPath, githubConfigPath, repoPath)
	if err != nil {
		return domain.TrackerLabelReport{Gap: err.Error()}
	}

	resolved, err := decodeResolved(out)
	if err != nil {
		return domain.TrackerLabelReport{Gap: err.Error()}
	}

	if resolved.Tracker != "github" {
		return domain.TrackerLabelReport{Tracker: resolved.Tracker}
	}
	if resolved.Repository == "" {
		return domain.TrackerLabelReport{
			Tracker: resolved.Tracker,
			Gap:     noGitHubRepoGap,
		}
	}

	existing, err := s.gh.List(ctx, resolved.Repository)
	if err != nil {
		return domain.TrackerLabelReport{
			Tracker:    resolved.Tracker,
			Repository: resolved.Repository,
			Missing:    slices.Clone(resolved.Required),
			Gap:        err.Error(),
		}
	}

	missing := ghlabel.Missing(resolved.Required, existing)
	created, err := ghlabel.CreateMissing(ctx, s.gh, resolved.Repository, missing)
	if err != nil {
		return domain.TrackerLabelReport{
			Tracker:    resolved.Tracker,
			Repository: resolved.Repository,
			Created:    created,
			Missing:    ghlabel.Missing(missing, created),
			Gap:        err.Error(),
		}
	}

	return domain.TrackerLabelReport{
		Tracker:    resolved.Tracker,
		Repository: resolved.Repository,
		Created:    created,
	}
}

func (s *Seeder) locateToolbox() (skillConfigPath, githubConfigPath string, err error) {
	getenv := s.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	var home string
	if s.home != nil {
		home = s.home()
	} else {
		home, _ = os.UserHomeDir()
	}

	gatePath, err := verifybridge.Locate(getenv, home)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", installSkillsGap, err)
	}

	toolboxRoot := filepath.Dir(filepath.Dir(gatePath))
	skillConfigPath = filepath.Join(toolboxRoot, "skill-config.mjs")
	if err := requireRegularFile(skillConfigPath); err != nil {
		return "", "", fmt.Errorf("%s: %w", installSkillsGap, err)
	}
	githubConfigPath = filepath.Join(toolboxRoot, "tracker", "github-config.mjs")
	if err := requireRegularFile(githubConfigPath); err != nil {
		return "", "", fmt.Errorf("%s: %w", installSkillsGap, err)
	}
	return skillConfigPath, githubConfigPath, nil
}

func requireRegularFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("missing %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

func (s *Seeder) defaultRunNode(ctx context.Context, skillConfigPath, githubConfigPath, repoPath string) ([]byte, error) {
	lookPath := s.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	nodePath, err := lookPath("node")
	if err != nil {
		return nil, fmt.Errorf("node not found on PATH: %w", err)
	}
	script, err := buildNodeScript(skillConfigPath, githubConfigPath, repoPath)
	if err != nil {
		return nil, err
	}

	nodeCtx, cancel := context.WithTimeout(ctx, nodeTimeout)
	defer cancel()

	cmd := exec.CommandContext(nodeCtx, nodePath, "--input-type=module", "-e", script)
	cmd.Env = append(os.Environ(), "LINEAR_API_KEY=", "TRACKER=")
	cmd.WaitDelay = nodeWaitDelay
	stdout := &limitedBuffer{limit: maxNodeStdout}
	stderr := &limitedBuffer{limit: maxNodeStderr}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.buf.String())
		if nodeCtx.Err() != nil {
			if detail != "" {
				return nil, fmt.Errorf("resolve tracker config: %w: %s", nodeCtx.Err(), detail)
			}
			return nil, fmt.Errorf("resolve tracker config: %w", nodeCtx.Err())
		}
		if detail != "" {
			return nil, fmt.Errorf("resolve tracker config: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("resolve tracker config: %w", err)
	}
	if stdout.exceeded {
		return nil, fmt.Errorf("resolve tracker config: node output exceeded %d bytes", maxNodeStdout)
	}
	return stdout.buf.Bytes(), nil
}

func buildNodeScript(skillConfigPath, githubConfigPath, repoPath string) (string, error) {
	skillLiteral, err := json.Marshal(skillConfigPath)
	if err != nil {
		return "", fmt.Errorf("encode skill-config path: %w", err)
	}
	githubLiteral, err := json.Marshal(githubConfigPath)
	if err != nil {
		return "", fmt.Errorf("encode github-config path: %w", err)
	}
	repoLiteral, err := json.Marshal(repoPath)
	if err != nil {
		return "", fmt.Errorf("encode repository path: %w", err)
	}
	return fmt.Sprintf(
		`import { pathToFileURL } from 'node:url';
const { loadSkillConfig } = await import(pathToFileURL(%s).href);
const { githubRequiredLabels } = await import(pathToFileURL(%s).href);
const config = loadSkillConfig({ cwd: %s });
const tracker = typeof config?.adapters?.tracker === 'string' ? config.adapters.tracker : '';
const out = { tracker };
if (tracker === 'github') {
  const gh = config?.trackerConfig?.github ?? {};
  out.repository = typeof gh.repository === 'string' ? gh.repository : '';
  out.required = githubRequiredLabels(gh).map((entry) => entry.name);
}
process.stdout.write(JSON.stringify(out) + '\n');
`,
		skillLiteral, githubLiteral, repoLiteral,
	), nil
}

type resolvedConfig struct {
	Tracker    string   `json:"tracker"`
	Repository string   `json:"repository"`
	Required   []string `json:"required"`
}

func decodeResolved(data []byte) (resolvedConfig, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return resolvedConfig{}, errors.New("empty node output")
	}
	if trimmed[0] != '{' {
		return resolvedConfig{}, errors.New("node output is not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var cfg resolvedConfig
	if err := dec.Decode(&cfg); err != nil {
		return resolvedConfig{}, fmt.Errorf("decode node output: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return resolvedConfig{}, errors.New("unexpected trailing data after JSON object")
	}
	if cfg.Tracker == "" {
		return resolvedConfig{}, errors.New("node output missing tracker field")
	}
	return cfg, nil
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if w.buf.Len() < w.limit {
		take := min(len(p), w.limit-w.buf.Len())
		_, _ = w.buf.Write(p[:take])
		if take < len(p) {
			w.exceeded = true
		}
	} else if len(p) > 0 {
		w.exceeded = true
	}
	return len(p), nil
}
