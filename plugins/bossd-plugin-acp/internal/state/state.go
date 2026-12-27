// Package state is what the ACP plugin and the chat client it launches share
// on disk: the agent's launch settings, and for each chat its transcript, the
// agent's own session id and the question it waits on.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/contract/plugin/agentsession"
)

const (
	dirPerm  = 0o700
	filePerm = 0o600

	agentFile      = "agent.json"
	optionsFile    = "options.json"
	metaFile       = "chat.json"
	transcriptFile = "transcript.jsonl"
)

// Agent is how to start one ACP agent.
type Agent = acpagent.Agent

// Dir is one agent's state directory.
type Dir string

// Agent reads the agent's launch settings, with the variables the person gave.
func (d Dir) Agent() (Agent, error) {
	var a Agent
	if err := readJSON(filepath.Join(string(d), agentFile), &a); err != nil {
		return Agent{}, fmt.Errorf("read agent settings: %w", err)
	}
	var given map[string]string
	if err := readJSON(filepath.Join(string(d), acpagent.EnvFile), &given); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Agent{}, fmt.Errorf("read the agent's variables: %w", err)
	}
	if len(given) > 0 {
		env := maps.Clone(a.Env)
		if env == nil {
			env = map[string]string{}
		}
		maps.Copy(env, given)
		a.Env = env
	}
	return a, nil
}

// SaveAgent records the agent's launch settings for the clients to read.
func (d Dir) SaveAgent(a Agent) error {
	return writeJSON(filepath.Join(string(d), agentFile), a)
}

// Chat is one chat's directory. Its id is the one bossd chose. Only a canonical
// UUID names a chat, so an id can never steer a path outside the store.
func (d Dir) Chat(id string) (Chat, bool) {
	if d == "" || !agentsession.IsCanonicalUUID(id) {
		return Chat{}, false
	}
	return Chat{ID: id, dir: filepath.Join(string(d), "chats", id)}, true
}

// ChatIDs lists every chat the agent has had.
func (d Dir) ChatIDs() []string {
	entries, err := os.ReadDir(filepath.Join(string(d), "chats"))
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && agentsession.IsCanonicalUUID(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

// Meta is what a chat needs besides its transcript.
type Meta struct {
	// AgentSessionID is the id the agent gave the session, used to load it.
	AgentSessionID string `json:"agent_session_id,omitempty"`
	WorkDir        string `json:"work_dir,omitempty"`
	Title          string `json:"title,omitempty"`
}

// Chat is one chat's files.
type Chat struct {
	ID  string
	dir string
}

// TranscriptPath is where the chat's records are.
func (c Chat) TranscriptPath() string { return filepath.Join(c.dir, transcriptFile) }

// Meta reads the chat's details, or none for a chat that never started.
func (c Chat) Meta() Meta {
	var m Meta
	_ = readJSON(filepath.Join(c.dir, metaFile), &m)
	return m
}

// SaveMeta replaces the chat's details.
func (c Chat) SaveMeta(m Meta) error { return writeJSON(filepath.Join(c.dir, metaFile), m) }

// Hook is a call that tells bossd a run has finished.
type Hook struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// ChatID limits the hook to one chat. Empty covers every chat in the
	// directory.
	ChatID string `json:"chat_id,omitempty"`
}

func (d Dir) hooksPath(workDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(workDir)))
	return filepath.Join(string(d), "hooks", hex.EncodeToString(sum[:8])+".json")
}

// Hooks lists the hooks armed for a chat working in workDir.
func (d Dir) Hooks(workDir, chatID string) []Hook {
	return slices.DeleteFunc(d.allHooks(workDir), func(h Hook) bool {
		return h.ChatID != "" && h.ChatID != chatID
	})
}

func (d Dir) allHooks(workDir string) []Hook {
	var hooks []Hook
	_ = readJSON(d.hooksPath(workDir), &hooks)
	return hooks
}

// SaveHook arms h in workDir, replacing the one for the same chat.
func (d Dir) SaveHook(workDir string, h Hook) error {
	return writeJSON(d.hooksPath(workDir), append(d.otherHooks(workDir, h.ChatID), h))
}

// RemoveHook disarms a chat's hook in workDir.
func (d Dir) RemoveHook(workDir, chatID string) error {
	return writeJSON(d.hooksPath(workDir), d.otherHooks(workDir, chatID))
}

func (d Dir) otherHooks(workDir, chatID string) []Hook {
	return slices.DeleteFunc(d.allHooks(workDir), func(h Hook) bool { return h.ChatID == chatID })
}

// Choice is one value of an agent's model or effort setting.
type Choice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Options are the settings the agent offered when it last opened a session.
type Options struct {
	Models       []Choice `json:"models,omitempty"`
	DefaultModel string   `json:"default_model,omitempty"`
	Efforts      []Choice `json:"efforts,omitempty"`
}

// Options reads what the agent last offered.
func (d Dir) Options() (Options, bool) {
	var o Options
	return o, readJSON(filepath.Join(string(d), optionsFile), &o) == nil
}

// SaveOptions records what the agent offers.
func (d Dir) SaveOptions(o Options) error {
	return writeJSON(filepath.Join(string(d), optionsFile), o)
}

var codePattern = regexp.MustCompile(`^[0-9a-z]{6}$`)

func (d Dir) pendingPath(code string) (string, bool) {
	if d == "" || !codePattern.MatchString(code) {
		return "", false
	}
	return filepath.Join(string(d), "pending", code+".json"), true
}

// SavePending records the question the code on a chat's screen stands for.
func (d Dir) SavePending(code string, q Question) error {
	path, ok := d.pendingPath(code)
	if !ok {
		return fmt.Errorf("invalid question code %q", code)
	}
	return writeJSON(path, q)
}

// Pending reads the question a code stands for, while it still waits.
func (d Dir) Pending(code string) (Question, bool) {
	path, ok := d.pendingPath(code)
	if !ok {
		return Question{}, false
	}
	var q Question
	return q, readJSON(path, &q) == nil
}

// RemovePending forgets a question once it is answered or withdrawn.
func (d Dir) RemovePending(code string) {
	if path, ok := d.pendingPath(code); ok {
		_ = os.Remove(path)
	}
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// writeJSON replaces the file in one step, so a reader never sees half of it.
func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Remove deletes the chat.
func (c Chat) Remove() error { return os.RemoveAll(c.dir) }
