package agentsignin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// programs stands in for the providers' own programs, printing what each
// printed when it was tried.
var programs = map[string]string{
	"codex": `printf 'Welcome to Codex\n1. Open this link\n   \033[94mhttps://auth.openai.com/codex/device\033[0m\n2. Enter this one-time code\n   \033[94mPCTL-JKQPM\033[0m\n'
[ -t 0 ] && exit 3
while [ ! -e "$GO" ]; do sleep 0.02; done
echo '{"tokens":{"access_token":"a","refresh_token":"r","id_token":"i"}}' > "$CODEX_HOME/auth.json"`,
	"claude": `printf '\033[2G\033[1mOpening\033[12Gbrowser\n\033]8;id=1;https://claude.ai/oauth/authorize?state=abc\007\033[38;5;248mhttps://claude.ai/oauth/authorize?state=abc\033[39m\033]8;;\007\r\n\r\nPaste code here if prompted\n'
read -r code
[ "$code" = "right#abc" ] || { printf 'OAuth\033[10Gerror: Invalid code\n'; sleep 30; }
echo 'Your OAuth token (valid for 1 year):'
echo 'sk-ant-oat01-0123456789abcdefghij-'
sleep 30`,
	"agy": `[ "$2" = --help ] && { echo '  --no-browser  Print the sign-in URL'; exit 0; }
[ "$*" = "login --no-browser" ] || exit 4
printf 'Open this URL:\n\n  https://accounts.google.com/o/oauth2/auth?state=abc\n\nPaste the authorization code (or full callback URL) and press Enter:\n'
read -r code
[ "$code" = wrong ] && { echo 'Error: token exchange failed: oauth2: "invalid_grant"' >&2; exit 1; }
mkdir -p "$HOME/.gemini/antigravity-cli"
echo "{\"token\":{\"refresh_token\":\"$code\"}}" > "$HOME/.gemini/antigravity-cli/antigravity-oauth-token"`,
	"grok": `printf 'Open https://accounts.x.ai/device?user_code=ABCD-EFGH in a browser\n'
echo '{"https://accounts.x.ai":{"key":"k","refresh_token":"r"}}' > "$GROK_HOME/auth.json"
sleep 0.2`,
	"gh": `[ "$1 $2" = "auth setup-git" ] && exit 0
printf '\n! First copy your one-time code: 12AB-34CD\nOpen this URL to continue in your web browser: https://github.com/login/device\n'
while [ ! -e "$GO" ]; do sleep 0.02; done`,
}

type stored struct{ provider, accountID, credential string }

func newTestManager(t *testing.T) (*Manager, chan stored, func()) {
	t.Helper()
	dir := t.TempDir()
	for name, script := range programs {
		// #nosec G306 -- the test's own program
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	approved := filepath.Join(dir, "approved")
	t.Setenv("GO", approved)
	got := make(chan stored, 4)
	m := NewManager(func(name string) (string, error) {
		path := filepath.Join(dir, name)
		_, err := os.Stat(path)
		return path, err
	}, func(_ context.Context, provider, accountID string, credential []byte) (string, error) {
		got <- stored{provider, accountID, string(credential)}
		return "account-1", nil
	}, zerolog.Nop())
	m.changed = make(chan struct{}, 16)
	t.Cleanup(m.Close)
	return m, got, func() {
		if err := os.WriteFile(approved, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// waitFor returns the sign-in once it is in the state wanted.
func waitFor(t *testing.T, m *Manager, id string, want State) Status {
	t.Helper()
	for {
		s, err := m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if s.State == want {
			return s
		}
		if s.State >= Done {
			t.Fatalf("sign-in is %+v, want state %d", s, want)
		}
		<-m.changed
	}
}

func start(t *testing.T, m *Manager, provider, accountID string) Status {
	t.Helper()
	s, err := m.Start(provider, accountID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestALinkAndACodeToTypeThereSignIn(t *testing.T) {
	m, got, approve := newTestManager(t)
	s := waitFor(t, m, start(t, m, "codex", "").ID, Waiting)
	if s.Link != "https://auth.openai.com/codex/device" || s.Code != "PCTL-JKQPM" || s.IsCodeWanted {
		t.Fatalf("waiting = %+v", s)
	}
	approve()
	s = waitFor(t, m, s.ID, Done)
	if s.AccountID != "account-1" || s.Link != "" || s.Code != "" {
		t.Fatalf("done = %+v", s)
	}
	if c := <-got; c != (stored{"codex", "", `{"access":"a","id_token":"i","refresh":"r"}`}) {
		t.Fatalf("stored %+v", c)
	}
}

func TestACodeFromThePageSignsIn(t *testing.T) {
	m, got, _ := newTestManager(t)
	for provider, want := range map[string]string{
		"claude": "sk-ant-oat01-0123456789abcdefghij-", "antigravity": `{"token":{"refresh_token":"right#abc"}}` + "\n",
	} {
		s := waitFor(t, m, start(t, m, provider, "account-9").ID, Waiting)
		if !s.IsCodeWanted || !strings.HasSuffix(s.Link, "state=abc") {
			t.Fatalf("waiting = %+v", s)
		}
		if _, err := m.Submit(s.ID, " right#abc\n"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, m, s.ID, Done)
		if c := <-got; c != (stored{provider, "account-9", want}) {
			t.Fatalf("stored %+v", c)
		}
	}
}

// Proves accounts.AC552901.
func TestAWrongCodeSaysToStartAgain_Accounts_AC552901(t *testing.T) {
	m, got, _ := newTestManager(t)
	s := waitFor(t, m, start(t, m, "claude", "").ID, Waiting)
	var refusal *Refusal
	for _, notACode := range []string{"two\nlines", "half-of-it"} {
		if _, err := m.Submit(s.ID, notACode); !errors.As(err, &refusal) {
			t.Fatalf("%q gave %v", notACode, err)
		}
	}
	// Refusing those left the page and its program waiting for the real one.
	if s, err := m.Get(s.ID); err != nil || s.State != Waiting || s.Link == "" {
		t.Fatalf("after a refusal = %+v, %v", s, err)
	}
	for provider, code := range map[string]string{"claude": "wrong#abc", "antigravity": "wrong"} {
		s := waitFor(t, m, start(t, m, provider, "").ID, Waiting)
		if _, err := m.Submit(s.ID, code); err != nil {
			t.Fatal(err)
		}
		if s = waitFor(t, m, s.ID, Failed); !strings.Contains(s.Failure, "didn’t accept that code") || len(got) != 0 {
			t.Fatalf("failed = %+v", s)
		}
	}
}

func TestGrokAndGitHubShowTheirLinkAndCode(t *testing.T) {
	m, got, approve := newTestManager(t)
	s := waitFor(t, m, start(t, m, GitHub, "").ID, Waiting)
	if s.Link != "https://github.com/login/device" || s.Code != "12AB-34CD" {
		t.Fatalf("waiting = %+v", s)
	}
	approve()
	if s = waitFor(t, m, s.ID, Done); s.AccountID != "" || len(got) != 0 {
		t.Fatalf("GitHub's login is its program's to keep, got %+v", s)
	}
	s = waitFor(t, m, start(t, m, "grok", "").ID, Waiting)
	if s.Link != "https://accounts.x.ai/device?user_code=ABCD-EFGH" || s.Code != "ABCD-EFGH" {
		t.Fatalf("waiting = %+v", s)
	}
	waitFor(t, m, s.ID, Done)
}

func TestAStoppedSignInStoresNothing(t *testing.T) {
	m, got, approve := newTestManager(t)
	first := waitFor(t, m, start(t, m, "codex", "").ID, Waiting)
	second := waitFor(t, m, start(t, m, "codex", "").ID, Waiting)
	waitFor(t, m, first.ID, Failed)
	m.Cancel(second.ID)
	waitFor(t, m, second.ID, Failed)
	approve()
	if len(got) != 0 {
		t.Fatal("a stopped sign-in stored an account")
	}
}

func TestGitHubCodeIsReadAsEachVersionPrintsIt(t *testing.T) {
	for _, output := range []string{
		"\n! First copy your one-time code: 12AB-34CD\n",
		"\n! One-time code (12AB-34CD) copied to clipboard\n",
	} {
		if p, ok := githubPrompt(output); !ok || p.code != "12AB-34CD" {
			t.Errorf("%q read as %+v", output, p)
		}
	}
}
