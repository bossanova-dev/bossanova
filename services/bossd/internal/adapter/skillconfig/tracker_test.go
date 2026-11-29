package skillconfig

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	return node
}

func initGitRepo(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "commit.gpgsign", "false")
	if origin != "" {
		runGit("remote", "add", "origin", origin)
	}
	return dir
}

func writeStubNode(t *testing.T, stdout, stderr string, code int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script stub node is POSIX-only")
	}
	dir := t.TempDir()
	outFile := filepath.Join(dir, "stdout")
	errFile := filepath.Join(dir, "stderr")
	if err := os.WriteFile(outFile, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(errFile, []byte(stderr), 0o644); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(dir, "node")
	body := "#!/bin/sh\n" +
		"cat '" + outFile + "'\n" +
		"cat '" + errFile + "' >&2\n" +
		"exit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(node, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return node
}

func TestDetectTrackerRealNode(t *testing.T) {
	node := requireNode(t)
	home := t.TempDir()
	runner := &Runner{Node: node, Home: home}

	t.Run("explicit adapters.tracker", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(`{"adapters":{"tracker":"github"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "github", Reason: "explicit"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("declared-block", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(`{"trackerConfig":{"github":{"repository":"acme/app"}}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "github", Reason: "declared-block"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("linear-api-key", func(t *testing.T) {
		dir := initGitRepo(t, "https://github.com/o/r.git")
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
			Dir:          dir,
			HasLinearKey: true,
		})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "linear", Reason: "linear-api-key"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("env-override linear", func(t *testing.T) {
		dir := initGitRepo(t, "https://github.com/o/r.git")
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
			Dir:             dir,
			TrackerOverride: "linear",
		})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "linear", Reason: "env-override"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("env-override github suppresses linear key", func(t *testing.T) {
		dir := initGitRepo(t, "https://github.com/o/r.git")
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
			Dir:             dir,
			HasLinearKey:    true,
			TrackerOverride: "github",
		})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "github", Reason: "github-origin", GitHubRepository: "o/r"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("github-origin", func(t *testing.T) {
		dir := initGitRepo(t, "https://github.com/o/r.git")
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "github", Reason: "github-origin", GitHubRepository: "o/r"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("request Home overrides runner Home for linear-mcp detection", func(t *testing.T) {
		linearHome := t.TempDir()
		if err := os.WriteFile(
			filepath.Join(linearHome, ".claude.json"),
			[]byte(`{"mcpServers":{"linear":{"url":"https://mcp.linear.app/mcp"}}}`),
			0o644,
		); err != nil {
			t.Fatal(err)
		}
		isolatedHome := t.TempDir()
		dir := initGitRepo(t, "https://github.com/o/r.git")

		runnerWithLinear := &Runner{Node: node, Home: linearHome}
		got, err := runnerWithLinear.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
			Dir:  dir,
			Home: isolatedHome,
		})
		if err != nil {
			t.Fatalf("DetectTracker with isolated Home: %v", err)
		}
		wantGitHub := domain.TrackerDetection{Tracker: "github", Reason: "github-origin", GitHubRepository: "o/r"}
		if got != wantGitHub {
			t.Fatalf("with isolated Home: got %+v, want %+v", got, wantGitHub)
		}

		got, err = runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
			Dir:  dir,
			Home: linearHome,
		})
		if err != nil {
			t.Fatalf("DetectTracker with linear Home: %v", err)
		}
		wantLinear := domain.TrackerDetection{Tracker: "linear", Reason: "linear-mcp"}
		if got != wantLinear {
			t.Fatalf("with linear Home: got %+v, want %+v", got, wantLinear)
		}
	})

	t.Run("default", func(t *testing.T) {
		dir := initGitRepo(t, "")
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if err != nil {
			t.Fatalf("DetectTracker: %v", err)
		}
		want := domain.TrackerDetection{Tracker: "linear", Reason: "default"}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("malformed json config", func(t *testing.T) {
		dir := initGitRepo(t, "")
		if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(`{invalid`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if !errors.Is(err, ErrNodeExit) {
			t.Fatalf("err = %v, want ErrNodeExit", err)
		}
		if got != (domain.TrackerDetection{}) {
			t.Fatalf("got non-empty detection on error: %+v", got)
		}
	})

	t.Run("non-object json config", func(t *testing.T) {
		for name, body := range map[string]string{
			"array":  `[]`,
			"null":   `null`,
			"string": `"linear"`,
		} {
			t.Run(name, func(t *testing.T) {
				dir := initGitRepo(t, "")
				if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				got, err := runner.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
				if !errors.Is(err, ErrNodeExit) {
					t.Fatalf("err = %v, want ErrNodeExit", err)
				}
				if got != (domain.TrackerDetection{}) {
					t.Fatalf("got non-empty detection on error: %+v", got)
				}
			})
		}
	})
}

func TestDetectTrackerFailureModes(t *testing.T) {
	dir := t.TempDir()

	t.Run("nonexistent explicit node path", func(t *testing.T) {
		r := &Runner{Node: "/nonexistent/node", Home: t.TempDir()}
		got, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if !errors.Is(err, ErrNodeMissing) {
			t.Fatalf("err = %v, want ErrNodeMissing", err)
		}
		if got != (domain.TrackerDetection{}) {
			t.Fatalf("got non-empty detection: %+v", got)
		}
	})

	t.Run("node absent from PATH", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		r := &Runner{Home: t.TempDir()}
		got, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
		if !errors.Is(err, ErrNodeMissing) {
			t.Fatalf("err = %v, want ErrNodeMissing", err)
		}
		if got != (domain.TrackerDetection{}) {
			t.Fatalf("got non-empty detection: %+v", got)
		}
	})

	cases := []struct {
		name   string
		stdout string
		stderr string
		code   int
		want   error
	}{
		{
			name:   "non-zero exit",
			stdout: "",
			stderr: "boom from node",
			code:   1,
			want:   ErrNodeExit,
		},
		{
			name:   "non-zero exit truncates long stderr",
			stdout: "",
			stderr: strings.Repeat("x", 900),
			code:   1,
			want:   ErrNodeExit,
		},
		{
			name:   "empty stdout exit 0",
			stdout: "",
			code:   0,
			want:   ErrEmptyOutput,
		},
		{
			name:   "whitespace stdout exit 0",
			stdout: "  \n\t\n",
			code:   0,
			want:   ErrEmptyOutput,
		},
		{
			name:   "non-JSON stdout",
			stdout: "not json",
			code:   0,
			want:   ErrBadJSON,
		},
		{
			name:   "trailing text after JSON",
			stdout: `{"tracker":"linear","reason":"default","repository":""} extra`,
			code:   0,
			want:   ErrBadJSON,
		},
		{
			name:   "second JSON value",
			stdout: `{"tracker":"linear","reason":"default","repository":""}{}`,
			code:   0,
			want:   ErrBadJSON,
		},
		{
			name:   "JSON array",
			stdout: `[]`,
			code:   0,
			want:   ErrBadJSON,
		},
		{
			name:   "unknown JSON field",
			stdout: `{"tracker":"linear","reason":"default","repository":"","extra":true}`,
			code:   0,
			want:   ErrShape,
		},
		{
			name:   "empty tracker",
			stdout: `{"tracker":"","reason":"default","repository":""}`,
			code:   0,
			want:   ErrShape,
		},
		{
			name:   "unknown reason code",
			stdout: `{"tracker":"linear","reason":"unknown-code","repository":""}`,
			code:   0,
			want:   ErrShape,
		},
		{
			name:   "github-origin without repository",
			stdout: `{"tracker":"github","reason":"github-origin","repository":""}`,
			code:   0,
			want:   ErrShape,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			node := writeStubNode(t, tc.stdout, tc.stderr, tc.code)
			r := &Runner{Node: node, Home: t.TempDir()}
			got, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got != (domain.TrackerDetection{}) {
				t.Fatalf("got non-empty detection: %+v", got)
			}
			if tc.stderr != "" && len(tc.stderr) <= 500 && !strings.Contains(err.Error(), tc.stderr) {
				t.Fatalf("err = %v, want stderr %q surfaced", err, tc.stderr)
			}
			if len(tc.stderr) > 500 {
				if !strings.Contains(err.Error(), "… (truncated)") {
					t.Fatalf("err = %v, want truncated stderr marker", err)
				}
				if strings.Contains(err.Error(), tc.stderr) {
					t.Fatalf("err = %v, stderr was not truncated", err)
				}
			}
		})
	}
}

func TestDetectTrackerInvalidDirDoesNotRunNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script stub node is POSIX-only")
	}
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "ran")
	node := filepath.Join(tmp, "node")
	script := "#!/bin/sh\necho ran > '" + marker + "'\necho '{\"tracker\":\"linear\",\"reason\":\"default\",\"repository\":\"\"}'\n"
	if err := os.WriteFile(node, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(tmp, "not-a-dir")
	if err := os.WriteFile(regularFile, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := &Runner{Node: node, Home: t.TempDir()}
	for name, dir := range map[string]string{
		"empty dir":    "",
		"missing dir":  filepath.Join(tmp, "does-not-exist"),
		"regular file": regularFile,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{Dir: dir})
			if err == nil {
				t.Fatalf("expected error for %s, got %+v", name, got)
			}
			if !strings.Contains(err.Error(), "repository has no readable checkout") {
				t.Fatalf("err = %v, want readable checkout message", err)
			}
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatalf("node ran for invalid dir %q", dir)
			}
		})
	}
}

func TestDetectTrackerCancelledContext(t *testing.T) {
	node := writeStubNode(t, `{"tracker":"linear","reason":"default","repository":""}`, "", 0)
	r := &Runner{Node: node, Home: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	got, err := r.DetectTracker(ctx, domain.TrackerDetectionRequest{Dir: t.TempDir()})
	if !errors.Is(err, ErrNodeTimeout) {
		t.Fatalf("err = %v, want ErrNodeTimeout", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got != (domain.TrackerDetection{}) {
		t.Fatalf("got non-empty detection: %+v", got)
	}
}

func TestDetectTrackerIsolatesChildEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script stub node is POSIX-only")
	}
	const secretKey = "lin_api_test_secret_value"
	const sentinelVal = "bossd_sentinel_secret"
	t.Setenv("LINEAR_API_KEY", secretKey)
	t.Setenv("BOSS_TEST_SENTINEL", sentinelVal)

	tmp := t.TempDir()
	home := t.TempDir()
	envOut := filepath.Join(tmp, "env.txt")
	argvOut := filepath.Join(tmp, "argv.txt")
	node := filepath.Join(tmp, "node")
	body := "#!/bin/sh\n" +
		"{\n" +
		"  printf 'LINEAR_API_KEY=%s\\n' \"${LINEAR_API_KEY-<unset>}\"\n" +
		"  printf 'BOSS_TEST_SENTINEL=%s\\n' \"${BOSS_TEST_SENTINEL-<unset>}\"\n" +
		"  printf 'PATH=%s\\n' \"${PATH-<unset>}\"\n" +
		"  printf 'HOME=%s\\n' \"${HOME-<unset>}\"\n" +
		"} > '" + envOut + "'\n" +
		"printf '%s\\n' \"$@\" > '" + argvOut + "'\n" +
		"printf '%s\\n' '{\"tracker\":\"linear\",\"reason\":\"linear-api-key\",\"repository\":\"\"}'\n"
	if err := os.WriteFile(node, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	r := &Runner{Node: node, Home: home}
	got, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
		Dir:          t.TempDir(),
		HasLinearKey: true,
	})
	if err != nil {
		t.Fatalf("DetectTracker: %v", err)
	}
	if got.Tracker != "linear" || got.Reason != "linear-api-key" {
		t.Fatalf("got %+v", got)
	}

	envBytes, err := os.ReadFile(envOut)
	if err != nil {
		t.Fatalf("read env capture: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(envBytes), "\n"), "\n")
	wantLines := []string{
		"LINEAR_API_KEY=<unset>",
		"BOSS_TEST_SENTINEL=<unset>",
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
	}
	if strings.Join(lines, "\n") != strings.Join(wantLines, "\n") {
		t.Fatalf("child env probe:\ngot:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(wantLines, "\n"))
	}

	argvBytes, err := os.ReadFile(argvOut)
	if err != nil {
		t.Fatalf("read argv capture: %v", err)
	}
	if strings.Contains(string(argvBytes), secretKey) || strings.Contains(string(argvBytes), sentinelVal) {
		t.Fatalf("secret leaked into child argv")
	}

	reqHome := t.TempDir()
	if _, err := r.DetectTracker(context.Background(), domain.TrackerDetectionRequest{
		Dir:  t.TempDir(),
		Home: reqHome,
	}); err != nil {
		t.Fatalf("DetectTracker with request Home: %v", err)
	}
	envBytes, err = os.ReadFile(envOut)
	if err != nil {
		t.Fatalf("read env capture after request Home: %v", err)
	}
	lines = strings.Split(strings.TrimSuffix(string(envBytes), "\n"), "\n")
	wantLines[3] = "HOME=" + reqHome
	if strings.Join(lines, "\n") != strings.Join(wantLines, "\n") {
		t.Fatalf("child env probe with request Home:\ngot:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(wantLines, "\n"))
	}
}
