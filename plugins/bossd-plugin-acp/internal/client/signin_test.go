package client

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

const (
	signInHome = "ACP_TEST_SIGN_IN_HOME"
	testKey    = "sk-test-only"
)

// TestMain lets the test binary be the agent, and that agent's sign-in program.
func TestMain(m *testing.M) {
	switch {
	case os.Getenv(signInHome) == "":
		os.Exit(m.Run())
	case os.Args[len(os.Args)-1] == "login":
		signInProgram()
	default:
		a := &lockedAgent{saved: filepath.Join(os.Getenv(signInHome), "key")}
		_, err := os.Stat(a.saved)
		a.isSignedIn = err == nil
		<-acp.NewAgentSideConnection(a, os.Stdout, os.Stdin).Done()
	}
}

// lockedAgent opens no session until it is started with a saved key.
type lockedAgent struct {
	acp.Agent
	saved      string
	isSignedIn bool
}

func (*lockedAgent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	return acp.InitializeResponse{ProtocolVersion: acp.ProtocolVersionNumber, AuthMethods: []acp.AuthMethod{
		{Terminal: &acp.AuthMethodTerminalInline{Id: "login", Name: "Log in", Type: "terminal", Args: []string{"login"}}},
	}}, nil
}

func (a *lockedAgent) NewSession(context.Context, acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	if !a.isSignedIn {
		return acp.NewSessionResponse{}, acp.NewAuthRequired(nil)
	}
	return acp.NewSessionResponse{SessionId: "open"}, nil
}

// signInProgram asks for a choice, a page that comes back here, and a key.
func signInProgram() {
	in := bufio.NewReader(os.Stdin)
	stty := exec.Command("stty", "raw", "-echo")
	stty.Stdin = os.Stdin
	_ = stty.Run()
	names, at := []string{"Work", "Personal"}, 0
	for key := ""; key != "\r"; {
		fmt.Print("\x1b[2J\x1b[HPick an account\r\n")
		for i, name := range names {
			fmt.Printf("%s %s\r\n", map[bool]string{true: "❯", false: " "}[i == at], name)
		}
		b, _ := in.ReadByte()
		if key = string(b); key == "B" {
			at = (at + 1) % len(names)
		}
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	returned := make(chan string)
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { returned <- r.URL.Query().Get("code") }))
	}()
	fmt.Printf("\x1b[2J\x1b[HVisit https://%s.test/?redirect_uri=%s\r\n", strings.ToLower(names[at]), url.QueryEscape("http://"+l.Addr().String()+"/back"))
	if <-returned != "ok" {
		os.Exit(1)
	}
	fmt.Print("\x1b[2J\x1b[HPaste your key: ")
	key, _ := in.ReadString('\r')
	fmt.Print(key)
	if os.WriteFile(filepath.Join(os.Getenv(signInHome), "key"), []byte(strings.TrimSpace(key)), 0o600) != nil {
		os.Exit(1)
	}
}

// person answers what the chat asks.
type person struct {
	silent
	t *testing.T
}

func (p person) Ask(_ context.Context, _ string, q state.Question) (state.Answer, error) {
	switch {
	case q.Title == "Sign in":
		return state.Answer{Options: []int{0}}, nil
	case strings.Contains(q.Text, "Pick an account"):
		return state.Answer{Options: []int{1}}, nil
	case strings.Contains(q.Text, "https://personal.test/"):
		_, rest, _ := strings.Cut(q.Text, "(")
		link, _, _ := strings.Cut(rest, ")")
		page, err := url.Parse(link)
		if err != nil {
			p.t.Error(err)
		}
		return state.Answer{Text: page.Query().Get("redirect_uri") + "?code=ok"}, nil
	case strings.Contains(q.Text, "Paste your key"):
		return state.Answer{Text: testKey}, nil
	}
	p.t.Errorf("unexpected question: %+v", q)
	return state.Answer{}, errNoAnswer
}

func TestAnAgentSignsInThroughItsOwnProgram_Chat_AC310501(t *testing.T) {
	home := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := state.Dir(t.TempDir())
	chat, _ := dir.Chat("11111111-2222-4333-8444-555555555555")
	s, err := Start(t.Context(), Options{
		Dir: dir, Chat: chat, WorkDir: t.TempDir(), Host: person{t: t},
		Agent: state.Agent{Name: "locked", Command: self, Env: map[string]string{signInHome: home}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if key, err := os.ReadFile(filepath.Join(home, "key")); err != nil || string(key) != testKey {
		t.Errorf("key = %q, %v", key, err)
	}
	if said, err := os.ReadFile(chat.TranscriptPath()); err != nil || strings.Contains(string(said), testKey) {
		t.Errorf("transcript = %s, %v", said, err)
	}
}
