package agentsignin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/recurser/bossalib/agentcred"
)

// GitHub is signed in to like an agent's provider, but its program keeps the
// login itself, so no account is stored for it.
const GitHub = "github"

// prompt is what the person has to act on.
type prompt struct{ link, code string }

// flow is how one provider's own program signs in.
type flow struct {
	name string // for people
	bin  string
	args func(ctx context.Context, bin string) []string
	env  func(home string) []string
	// wantsCode is set when the page ends by showing a code to pass back. The
	// program then needs a terminal to read it from.
	wantsCode bool
	// isCode, when set, says whether pasted text can be the code at all. One
	// that can't is refused while the page is still good, so it can be pasted again.
	isCode func(string) bool
	prompt func(output string) (prompt, bool)
	// credential returns what the program got, or nil while it has nothing. It
	// is asked as output arrives, and once more when the program has ended.
	credential func(home, output string, hasEnded bool) ([]byte, error)
	// after runs once the program has ended well.
	after func(ctx context.Context, bin string) error
	// failure explains output the person can do something about, or "".
	failure func(output string) string
}

const helpTimeout = 10 * time.Second

var flows = map[string]flow{
	"codex": {
		name: "Codex", bin: "codex",
		args: fixed("login", "--device-auth"),
		env:  func(home string) []string { return []string{"CODEX_HOME=" + home} },
		prompt: func(output string) (prompt, bool) {
			p, ok := agentcred.ParseCodexDeviceAuthPrompt(output)
			return prompt{link: p.URL, code: p.Code}, ok
		},
		credential: tokenFile(codexCredential, "auth.json"),
		failure: func(output string) string {
			if !agentcred.ParseCodexDeviceAuthDisabled(output) {
				return ""
			}
			return "This ChatGPT account doesn’t allow signing in with a code yet. On chatgpt.com, open Settings, then Security, turn on “Enable device code authorization for Codex”, and start again."
		},
	},
	"grok": {
		name: "Grok", bin: "grok",
		args: fixed("login", "--device-auth"),
		// The empty GROK_AUTH_PATH keeps an ambient one from receiving the credential.
		env:        func(home string) []string { return []string{"GROK_HOME=" + home, "GROK_AUTH_PATH="} },
		prompt:     grokPrompt,
		credential: tokenFile(grokCredential, "auth.json"),
	},
	"antigravity": {
		name: "Antigravity", bin: "agy",
		args: antigravityArgs,
		// SSH_CLIENT makes agy keep its token in a file, not the machine's keyring.
		env:       func(home string) []string { return []string{"HOME=" + home, "SSH_CLIENT=1"} },
		wantsCode: true,
		prompt:    link(googleLinkRE),
		credential: tokenFile(antigravityCredential,
			".gemini/antigravity-cli/antigravity-oauth-token", ".gemini/antigravity-cli/antigravity-oauth-token-unified"),
		failure: func(output string) string {
			if !strings.Contains(output, "token exchange failed") {
				return ""
			}
			return "Google didn’t accept that code. Start again, and paste the new code."
		},
	},
	"claude": {
		name: "Claude", bin: "claude",
		args: fixed("setup-token"),
		// The person opens the link, perhaps on another device, so the machine
		// must not open a browser of its own.
		env:       func(home string) []string { return []string{"CLAUDE_CONFIG_DIR=" + home, "BROWSER=true"} },
		wantsCode: true,
		isCode:    func(code string) bool { return strings.Contains(code, "#") },
		prompt:    link(claudeLinkRE),
		credential: func(_, output string, _ bool) ([]byte, error) {
			if m := claudeTokenLineRE.FindStringSubmatch(agentcred.StripANSI(output)); m != nil {
				return []byte(m[1]), nil
			}
			return nil, nil
		},
		failure: func(output string) string {
			// claude places some words with cursor moves, which leave no space.
			text := strings.Join(strings.Fields(agentcred.StripANSI(output)), "")
			if !strings.Contains(text, "OAutherror") && !strings.Contains(text, "doesn'tlooklikethefullcode") {
				return ""
			}
			return "Claude didn’t accept that code. Start again, and paste the new code."
		},
	},
	GitHub: {
		name: "GitHub", bin: "gh",
		// "workflow" lets an agent push a change to a GitHub Actions file.
		args:   fixed("auth", "login", "--web", "--hostname", "github.com", "--git-protocol", "https", "--skip-ssh-key", "--scopes", "workflow"),
		env:    func(string) []string { return []string{"BROWSER=true"} },
		prompt: githubPrompt,
		after: func(ctx context.Context, bin string) error {
			// Without this git asks for a password when an agent pushes.
			return exec.CommandContext(ctx, bin, "auth", "setup-git", "--hostname", "github.com").Run() // #nosec G204 -- the gh the daemon found
		},
	},
}

var (
	// Each link must be followed by a space, so a link cut off by the edge of a
	// read is never taken for the whole one.
	googleLinkRE = regexp.MustCompile(`(https://accounts\.google\.com/\S+)\s`)
	claudeLinkRE = regexp.MustCompile(`(https://(?:[a-z]+\.)?claude\.(?:ai|com)/\S*oauth/authorize\S+)\s`)
	grokLinkRE   = regexp.MustCompile(`(https://accounts\.x\.ai/\S*[?&]user_code=([A-Za-z0-9-]+)\S*)\s`)
	// gh prints "one-time code: AB12-CD34", or since 2.108 "One-time code (AB12-CD34) copied to clipboard".
	githubCodeRE = regexp.MustCompile(`\b([A-Z0-9]{4}-[A-Z0-9]{4})[\s)]`)

	claudeTokenLineRE = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(sk-ant-[A-Za-z0-9_-]{20,})\s`)
)

func fixed(args ...string) func(context.Context, string) []string {
	return func(context.Context, string) []string { return args }
}

// antigravityArgs uses agy's login command where it has one. An older agy only
// signs in on the way to a prompt, and gives the person a minute for it.
func antigravityArgs(ctx context.Context, bin string) []string {
	ctx, cancel := context.WithTimeout(ctx, helpTimeout)
	defer cancel()
	help, _ := exec.CommandContext(ctx, bin, "login", "--help").CombinedOutput() // #nosec G204 -- the agy the daemon found
	if strings.Contains(string(help), "--no-browser") {
		return []string{"login", "--no-browser"}
	}
	return []string{"-p", "/usage", "--output-format", "json"}
}

func link(re *regexp.Regexp) func(string) (prompt, bool) {
	return func(output string) (prompt, bool) {
		m := re.FindStringSubmatch(agentcred.StripANSI(output))
		if m == nil {
			return prompt{}, false
		}
		return prompt{link: m[1]}, true
	}
}

func grokPrompt(output string) (prompt, bool) {
	m := grokLinkRE.FindStringSubmatch(agentcred.StripANSI(output))
	if m == nil {
		return prompt{}, false
	}
	return prompt{link: m[1], code: m[2]}, true
}

func githubPrompt(output string) (prompt, bool) {
	m := githubCodeRE.FindStringSubmatch(agentcred.StripANSI(output))
	if m == nil {
		return prompt{}, false
	}
	return prompt{link: "https://github.com/login/device", code: m[1]}, true
}

// tokenFile reads the credential from the first of paths, under the private
// home, that the program wrote.
func tokenFile(parse func([]byte) ([]byte, error), paths ...string) func(string, string, bool) ([]byte, error) {
	return func(home, _ string, hasEnded bool) ([]byte, error) {
		if !hasEnded {
			return nil, nil
		}
		for _, path := range paths {
			blob, err := os.ReadFile(filepath.Join(home, path)) // #nosec G304 -- a fixed name in our own private folder
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			return parse(blob)
		}
		return nil, errors.New("the program ended without writing a credential")
	}
}

func codexCredential(blob []byte) ([]byte, error) {
	auth, err := agentcred.ValidateCodexAuthJSON(blob)
	if err != nil {
		return nil, err
	}
	return agentcred.CodexAgentAccountStoreJSON(auth)
}

func grokCredential(blob []byte) ([]byte, error) {
	_, err := agentcred.ParseGrokAuth(blob)
	return blob, err
}

func antigravityCredential(blob []byte) ([]byte, error) {
	var file struct {
		Token struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		} `json:"token"`
	}
	if json.Unmarshal(blob, &file) != nil || file.Token.Access == "" && file.Token.Refresh == "" {
		return nil, errors.New("not an antigravity token file with a login in it")
	}
	return blob, nil
}
