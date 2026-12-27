package accountflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// LoginOptions configures the `boss account add` and `boss account reauth`
// flows of an agent whose CLI signs in through the browser and leaves its
// credential in one file.
type LoginOptions struct {
	Exec     Exec
	Prompter Prompter
	Client   AgentAccountClient
	Bin      string                 // default: the provider's own command
	BinEnv   []string               // extra environment required by the resolved binary
	HomeDir  func() (string, error) // default: 0700 os.MkdirTemp
	Timeout  time.Duration          // OAuth login deadline, default 10m
	Label    string
	Priority int32
}

// cliLogin is how one agent's CLI signs in under a private home folder.
type cliLogin struct {
	provider string
	name     string // for people
	bin      string
	args     []string
	env      func(home string) []string
	// tokenPath is the file the login writes, relative to the home.
	tokenPath string
	// announce turns a line of output into what to tell the person, or "".
	announce func(line string) string
	validate func(blob []byte) error
}

const (
	antigravityTokenRelPath = ".gemini/antigravity-cli/antigravity-oauth-token"
	grokTokenRelPath        = "auth.json"
)

var cliLogins = []cliLogin{
	{
		// `agy -p /usage` under a fresh HOME signs in first. SSH_CLIENT=1 makes agy
		// skip the OS keyring and write its file-based token store.
		provider:  "antigravity",
		name:      "Antigravity",
		bin:       "agy",
		args:      []string{"-p", "/usage", "--output-format", "json"},
		env:       func(home string) []string { return []string{"HOME=" + home, "SSH_CLIENT=1"} },
		tokenPath: antigravityTokenRelPath,
		announce: func(line string) string {
			if !strings.HasPrefix(line, "https://accounts.google.com/") {
				return ""
			}
			return fmt.Sprintf("Open %s in your browser, sign in, and paste the authorization code when prompted…", line)
		},
		validate: validateAntigravityTokenJSON,
	},
	{
		// The device login needs no terminal and no browser on this machine. The
		// empty GROK_AUTH_PATH keeps an ambient one from receiving the credential.
		provider:  "grok",
		name:      "Grok",
		bin:       "grok",
		args:      []string{"login", "--device-auth"},
		env:       func(home string) []string { return []string{"GROK_HOME=" + home, "GROK_AUTH_PATH="} },
		tokenPath: grokTokenRelPath,
		announce:  announceGrokLogin,
		validate:  validateGrokAuthJSON,
	},
}

func announceGrokLogin(line string) string {
	link, err := url.Parse(line)
	if err != nil || link.Host != "accounts.x.ai" {
		return ""
	}
	return fmt.Sprintf("Open %s in your browser, check that it shows the code %s, and approve it…", line, link.Query().Get("user_code"))
}

func loginFor(provider string) (cliLogin, error) {
	for _, l := range cliLogins {
		if l.provider == provider {
			return l, nil
		}
	}
	return cliLogin{}, fmt.Errorf("%s has no browser login flow", provider)
}

// LoginBinary is the command whose login RunLoginAdd drives for provider, or ""
// when the provider signs in another way.
func LoginBinary(provider string) string {
	l, err := loginFor(provider)
	if err != nil {
		return ""
	}
	return l.bin
}

// RunLoginAdd registers an account by driving the provider's CLI login under a
// private temporary home, then stores and verifies the credential it wrote.
func RunLoginAdd(ctx context.Context, provider string, o LoginOptions) error {
	login, err := loginFor(provider)
	if err != nil {
		return err
	}
	stored, err := login.capture(ctx, o)
	if err != nil {
		return err
	}
	label, err := promptIdentity(ctx, o.Prompter, o.Client, provider, o.Label, false)
	if err != nil {
		return err
	}
	return storeAndTest(ctx, o.Prompter, o.Client, provider, label, o.Priority, stored, "")
}

// RunLoginReauth replaces an existing account's stored credential in place via
// RefreshAgentAccount with TestAfterSave.
func RunLoginReauth(ctx context.Context, provider string, o LoginOptions, accountID string) error {
	login, err := loginFor(provider)
	if err != nil {
		return err
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return errors.New("account id is required to reauthenticate")
	}
	if err := login.requireAccount(ctx, o.Client, accountID); err != nil {
		return err
	}
	stored, err := login.capture(ctx, o)
	if err != nil {
		return err
	}
	resp, refreshErr := o.Client.RefreshAgentAccount(ctx, &pb.RefreshAgentAccountRequest{
		Id:            accountID,
		Credential:    stored,
		TestAfterSave: true,
	})
	outcome, reason := classifyRefresh(resp, refreshErr)
	switch outcome {
	case testVerified:
		o.Prompter.Say("%s", ReauthVerifiedLine(accountID, resp.GetAccount(), time.Now()))
		return nil
	case testUnavailable:
		o.Prompter.Say("%s", ReauthUnverifiedLine(accountID, reason))
		return nil
	default:
		if refreshErr != nil {
			return fmt.Errorf("reauthenticate account %s: %w", accountID, refreshErr)
		}
		return fmt.Errorf("reauthenticate account %s: the new credential was stored but verification failed (%s); the account stays unavailable until a reauthentication verifies", accountID, reason)
	}
}

func (l cliLogin) requireAccount(ctx context.Context, c AgentAccountClient, accountID string) error {
	accounts, err := c.ListAgentAccounts(ctx, "", false)
	if err != nil {
		return fmt.Errorf("look up account %s: %w", accountID, err)
	}
	for _, a := range accounts {
		if a.GetId() != accountID {
			continue
		}
		if provider := strings.ToLower(a.GetProvider()); provider != l.provider {
			return fmt.Errorf("account %s is a %s account; this flow re-runs the %s login. Use `boss account refresh %s` with a replacement credential instead", accountID, provider, l.name, accountID)
		}
		return nil
	}
	return fmt.Errorf("no account with id %s (run `boss account ls` to see the ids)", accountID)
}

func (l cliLogin) capture(ctx context.Context, o LoginOptions) ([]byte, error) {
	if o.Bin == "" {
		o.Bin = l.bin
	}
	if o.Timeout <= 0 {
		o.Timeout = defaultFlowTimeout
	}
	if o.HomeDir == nil {
		o.HomeDir = func() (string, error) { return tempDir("boss-account-" + l.provider + "-*") }
	}
	home, cleanup, err := isolatedTempHome(o.HomeDir, o.Prompter, "HOME")
	if err != nil {
		return nil, err
	}
	defer cleanup()

	blob, err := l.run(ctx, o, home)
	if err != nil {
		return nil, err
	}
	if err := l.validate(blob); err != nil {
		return nil, fmt.Errorf("%s login did not produce a valid credential; nothing stored: %w", l.provider, err)
	}
	return blob, nil
}

func (l cliLogin) run(ctx context.Context, o LoginOptions, home string) ([]byte, error) {
	proc, err := o.Exec.Start(ctx, o.Bin, l.args, append(l.env(home), o.BinEnv...))
	if err != nil {
		return nil, err
	}

	tctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	type result struct {
		err  error
		last []string
	}
	done := make(chan result, 1)
	go func() {
		var all []string
		for line := range proc.Lines() {
			all = append(all, line)
			if say := l.announce(strings.TrimSpace(line)); say != "" {
				o.Prompter.Say("%s", say)
			}
		}
		done <- result{err: proc.Wait(), last: all}
	}()

	select {
	case res := <-done:
		if res.err != nil {
			return nil, fmt.Errorf("%s login exited with error (%w); last output: %s", l.bin, res.err, strings.Join(lastN(res.last, 3), " | "))
		}
		// #nosec G304 -- reads the token file the login flow just wrote inside our temp home
		data, rerr := os.ReadFile(filepath.Join(home, l.tokenPath))
		if rerr != nil {
			return nil, fmt.Errorf("%s exited cleanly but wrote no %s under %s: %w", l.bin, l.tokenPath, home, rerr)
		}
		return data, nil
	case <-tctx.Done():
		_ = proc.Kill()
		return nil, fmt.Errorf("%s login timed out (abandoned?)", l.provider)
	}
}

func validateAntigravityTokenJSON(blob []byte) error {
	var payload struct {
		Token struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		} `json:"token"`
	}
	if err := json.Unmarshal(blob, &payload); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if strings.TrimSpace(payload.Token.RefreshToken) == "" && strings.TrimSpace(payload.Token.AccessToken) == "" {
		return errors.New("missing token.refresh_token or token.access_token")
	}
	return nil
}

func validateGrokAuthJSON(blob []byte) error {
	_, err := agentcred.ParseGrokAuth(blob)
	return err
}
