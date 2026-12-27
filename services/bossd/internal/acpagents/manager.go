package acpagents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/contract/plugin/acpagent"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/safego"
)

const (
	registryTimeout = 30 * time.Second
	// An agent's archive can be a few hundred megabytes.
	installTimeout = 15 * time.Minute
	// People keep the list open while an agent downloads, and it is read again
	// each second then.
	registryAge      = 10 * time.Minute
	maxVariableBytes = 32 << 10
	saveAttempts     = 3
)

var validVariable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// State is where this machine stands with one agent of the registry.
type State int

const (
	Available State = iota
	Installing
	Added
	Failed
	// CommandOnly has no download that can be checked.
	CommandOnly
)

// Item is one agent of the registry as this machine stands with it.
type Item struct {
	Name, DisplayName, Description, Version string
	State                                   State
	// Percent of the download that has arrived, while Installing.
	Percent int
	// Failure is for the person to read, once Failed.
	Failure string
}

// Loader runs an agent's plugin inside the daemon.
type Loader interface {
	// LoadAgent starts the agent's plugin, in place of one of that name.
	LoadAgent(ctx context.Context, cfg config.PluginConfig, settings config.Settings) error
	// UnloadAgent stops it. Its open chats end; their rows stay.
	UnloadAgent(ctx context.Context, name string)
}

// Request is what a person asked to save for one agent.
type Request struct {
	// Name is the registry's id, or what the person called the command.
	Name         string
	FromRegistry bool
	// Command runs the agent, when it isn't from the registry. With neither,
	// only the variable is saved, for an agent already added.
	Command                     string
	VariableName, VariableValue string
}

// Manager adds agents to this machine and takes them away while the daemon runs.
type Manager struct {
	registry  Registry
	installer Installer
	loader    Loader
	logger    zerolog.Logger

	// background outlives the request that started an install.
	background context.Context
	stop       context.CancelFunc
	running    sync.WaitGroup

	// changing serialises changes to settings.json and the loaded plugins.
	changing sync.Mutex

	mu       sync.Mutex
	installs map[string]*install // guarded by mu
	entries  []Entry             // guarded by mu
	readAt   time.Time           // guarded by mu
}

type install struct {
	cancel  context.CancelFunc
	percent int
	failure string // set once it failed
}

// NewManager returns a Manager. lookPath finds a command as an agent would.
func NewManager(registryAddress string, lookPath func(string) (string, error), loader Loader, logger zerolog.Logger) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	return &Manager{
		registry:  Registry{Client: &http.Client{Timeout: registryTimeout}, URL: registryAddress},
		installer: Installer{Client: &http.Client{Timeout: installTimeout, CheckRedirect: onlySecure}, LookPath: lookPath},
		loader:    loader, logger: logger.With().Str("component", "acp-agents").Logger(),
		background: ctx, stop: stop, installs: map[string]*install{},
	}
}

// Close stops the installs that are running and waits for them.
func (m *Manager) Close() {
	m.stop()
	m.running.Wait()
}

// Items lists the registry's agents that have no plugin of their own.
func (m *Manager) Items(ctx context.Context) ([]Item, error) {
	entries, err := m.registryEntries(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	added := map[string]bool{}
	for _, a := range config.ACPAgents(settings) {
		added[a.Name] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]Item, 0, len(entries))
	for _, e := range entries {
		impossible := e.installable()
		if builtIn[e.ID] != "" || !validName.MatchString(e.ID) || errors.Is(impossible, errNotForPlatform) && !added[e.ID] {
			continue
		}
		item := Item{Name: e.ID, DisplayName: e.Name, Description: e.Description, Version: e.Version}
		running := m.installs[e.ID]
		switch {
		case running != nil && running.failure == "":
			item.State, item.Percent = Installing, running.percent
		case added[e.ID]:
			item.State = Added
		case running != nil:
			item.State, item.Failure = Failed, running.failure
		case impossible != nil:
			item.State = CommandOnly
		}
		items = append(items, item)
	}
	return items, nil
}

func (m *Manager) registryEntries(ctx context.Context) ([]Entry, error) {
	m.mu.Lock()
	entries, readAt := m.entries, m.readAt
	m.mu.Unlock()
	if entries != nil && time.Since(readAt) < registryAge {
		return entries, nil
	}
	fresh, err := m.registry.Entries(ctx)
	if err != nil {
		if entries != nil {
			return entries, nil // an old list beats none
		}
		m.logger.Warn().Err(err).Msg("could not read the agent registry")
		return nil, refusef("The list of agents couldn’t be read. Check the machine’s connection, then try again.")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries, m.readAt = fresh, time.Now()
	return fresh, nil
}

// Save adds or updates an agent and returns the name it runs under. An agent
// from the registry is still Installing when Save returns; Items follows it.
func (m *Manager) Save(ctx context.Context, r Request) (string, State, error) {
	settings, err := config.Load()
	if err != nil {
		return "", Failed, fmt.Errorf("load settings: %w", err)
	}
	name := agentName(r.Name)
	if err := checkName(settings, name); err != nil {
		return "", Failed, err
	}
	if err := checkVariable(r); err != nil {
		return "", Failed, err
	}
	if !r.FromRegistry && r.Command == "" && !config.IsACPAgentName(settings, name) {
		return "", Failed, refusef("“%s” hasn’t been added to this machine.", name)
	}
	if r.FromRegistry || r.Command != "" {
		if _, err := acpPlugin(settings); err != nil {
			return "", Failed, err
		}
	}
	switch {
	case r.FromRegistry:
		return m.startInstall(ctx, name, r.variable())
	case r.Command != "":
		return m.addCommand(ctx, name, r)
	}
	m.changing.Lock()
	defer m.changing.Unlock()
	if err := m.saveVariable(name, r.variable()); err != nil {
		return "", Failed, err
	}
	return name, Added, nil
}

// variable is the key the request carries, if any.
func (r Request) variable() map[string]string {
	if r.VariableName == "" {
		return nil
	}
	return map[string]string{r.VariableName: r.VariableValue}
}

func checkVariable(r Request) error {
	switch {
	case r.VariableName == "" && r.VariableValue == "":
		return nil
	case !validVariable.MatchString(r.VariableName):
		return refusef("A key’s name is letters, digits and underscores, such as OPENAI_API_KEY.")
	case r.VariableValue == "":
		return refusef("Enter the key.")
	case len(r.VariableValue) > maxVariableBytes || strings.ContainsRune(r.VariableValue, 0):
		return refusef("That key can’t be used.")
	}
	return nil
}

// saveVariable keeps a key for an agent that is there, so that a failed install
// leaves none behind. The caller holds changing.
func (m *Manager) saveVariable(name string, variable map[string]string) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	if !config.IsACPAgentName(settings, name) {
		return refusef("“%s” hasn’t been added to this machine.", name)
	}
	dir, err := config.ACPStateDir(settings, name)
	if err != nil {
		return err
	}
	return saveEnv(dir, variable)
}

// forgetInstall stops an install of name and drops what the last one said.
func (m *Manager) forgetInstall(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if running := m.installs[name]; running != nil {
		running.cancel()
		delete(m.installs, name)
	}
}

func (m *Manager) addCommand(ctx context.Context, name string, r Request) (string, State, error) {
	words, err := splitCommand(r.Command)
	if err != nil {
		return "", Failed, err
	}
	if _, err := m.installer.LookPath(words[0]); err != nil {
		return "", Failed, refusef("“%s” isn’t a command on this machine.", words[0])
	}
	agent := acpagent.Agent{Name: name, Command: words[0], Args: words[1:]}
	if title := strings.TrimSpace(r.Name); title != name {
		agent.DisplayName = title
	}
	m.forgetInstall(name)
	if err := m.add(ctx, agent, r.variable()); err != nil {
		m.logger.Error().Err(err).Str("agent", name).Msg("could not add an agent by its command")
		return "", Failed, refusef("%s", failureWords(err))
	}
	return name, Added, nil
}

func (m *Manager) startInstall(ctx context.Context, name string, variable map[string]string) (string, State, error) {
	if own := builtIn[name]; own != "" {
		return "", Failed, refusef("“%s” is already the name of an agent or plugin. Choose another.", own)
	}
	entries, err := m.registryEntries(ctx)
	if err != nil {
		return "", Failed, err
	}
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.ID == name })
	if i < 0 {
		return "", Failed, refusef("The registry has no agent “%s”.", name)
	}
	if err := entries[i].installable(); err != nil {
		return "", Failed, refusef("%s", failureWords(err))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if running := m.installs[name]; running != nil && running.failure == "" {
		if len(variable) > 0 {
			return "", Failed, refusef("It’s still downloading. Add its key once it’s ready.")
		}
		return name, Installing, nil
	}
	if m.background.Err() != nil {
		return "", Failed, refusef("This machine’s daemon is stopping. Try again in a moment.")
	}
	background, cancel := context.WithTimeout(m.background, installTimeout)
	running := &install{cancel: cancel}
	m.installs[name] = running
	m.running.Add(1)
	safego.Go(m.logger, func() {
		defer m.running.Done()
		defer cancel()
		m.install(background, running, entries[i], variable)
	})
	return name, Installing, nil
}

func (m *Manager) install(ctx context.Context, running *install, e Entry, variable map[string]string) {
	failure := "It couldn’t be installed. The machine’s log says why." // a panic's
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		running.failure = failure
		if failure == "" && m.installs[e.ID] == running {
			delete(m.installs, e.ID)
		}
	}()
	err := m.installAndAdd(ctx, running, e, variable)
	if err == nil {
		failure = ""
		return
	}
	failure = failureWords(err)
	m.logger.Error().Err(err).Str("agent", e.ID).Msg("could not add an agent from the registry")
}

func (m *Manager) installAndAdd(ctx context.Context, running *install, e Entry, variable map[string]string) error {
	settings, err := config.Load()
	if err != nil {
		return err
	}
	dir, err := config.ACPStateDir(settings, e.ID)
	if err != nil {
		return err
	}
	installer := m.installer
	installer.Progress = func(percent int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		running.percent = percent
	}
	agent, err := installer.Install(ctx, e, dir)
	if err != nil {
		return err
	}
	return m.add(ctx, agent, variable)
}

// acpPlugin is the plugin that runs every added agent.
func acpPlugin(settings config.Settings) (string, error) {
	path, ok := config.ACPPluginPath(append(slices.Clone(settings.Plugins), config.DiscoverPlugins()...))
	if !ok {
		return "", refusef("This machine’s Bossanova is missing the plugin that runs added agents. Reinstall Bossanova there, then try again.")
	}
	return path, nil
}

// add writes the agent to the settings, loads it and keeps its key. When it
// cannot be loaded, the settings get back what they had under its name.
func (m *Manager) add(ctx context.Context, a acpagent.Agent, variable map[string]string) error {
	m.changing.Lock()
	defer m.changing.Unlock()
	if err := ctx.Err(); err != nil { // removed, or added another way, meanwhile
		return err
	}
	settings, err := config.Load()
	if err != nil {
		return err
	}
	if err := checkName(settings, a.Name); err != nil {
		return err
	}
	pluginPath, err := acpPlugin(settings)
	if err != nil {
		return err
	}
	entry, err := pluginEntry(a, pluginPath)
	if err != nil {
		return err
	}
	if _, rejected := config.VerifyConfiguredPlugins([]config.PluginConfig{entry}); len(rejected) > 0 {
		return fmt.Errorf("refusing the ACP plugin: %s", rejected[0].Reason)
	}
	after, err := changeSettings(func(doc *config.Document, _ config.Settings) { doc.SavePlugin(entry) })
	if err != nil {
		return err
	}
	isAgent := func(p config.PluginConfig) bool { return p.Name == a.Name }
	if err := m.loader.LoadAgent(ctx, after.Plugins[slices.IndexFunc(after.Plugins, isAgent)], after); err != nil {
		_, undoErr := changeSettings(func(doc *config.Document, _ config.Settings) {
			if i := slices.IndexFunc(settings.Plugins, isAgent); i >= 0 {
				doc.SavePlugin(settings.Plugins[i])
			} else {
				doc.RemovePlugin(a.Name)
			}
		})
		return fmt.Errorf("load the agent: %w", errors.Join(err, undoErr))
	}
	if len(variable) == 0 {
		return nil
	}
	return m.saveVariable(a.Name, variable)
}

// Remove takes an added agent away, with its keys and its download. defaultAgent
// picks the one to use in place of a removed one that was the default.
func (m *Manager) Remove(ctx context.Context, name string, defaultAgent func(removed string) string) error {
	m.changing.Lock()
	defer m.changing.Unlock()
	settings, err := config.Load()
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	if !config.IsACPAgentName(settings, name) {
		return refusef("“%s” hasn’t been added to this machine.", name)
	}
	dir, err := config.ACPStateDir(settings, name)
	if err != nil {
		return err
	}
	m.forgetInstall(name)
	// The settings go first: when they can't be saved, nothing has changed.
	_, err = changeSettings(func(doc *config.Document, s config.Settings) {
		doc.RemovePlugin(name)
		if s.DefaultAgent == name {
			doc.Set(defaultAgent(name), "default_agent")
		}
	})
	if err != nil {
		return err
	}
	m.loader.UnloadAgent(ctx, name)
	// Its chats stay, but the next agent of this name must not get its keys.
	if err := os.Remove(filepath.Join(dir, acpagent.EnvFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete the agent's keys: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, versionsDir)); err != nil {
		m.logger.Warn().Err(err).Str("agent", name).Msg("could not delete a removed agent's download")
	}
	return nil
}

// changeSettings edits settings.json, again from its new contents when someone
// else wrote it meanwhile, and returns the settings as saved.
func changeSettings(edit func(*config.Document, config.Settings)) (config.Settings, error) {
	path, err := config.Path()
	if err != nil {
		return config.Settings{}, err
	}
	for range saveAttempts {
		doc, loadErr := config.LoadDocument(path)
		if loadErr != nil {
			return config.Settings{}, loadErr
		}
		before, loadErr := doc.Settings()
		if loadErr != nil {
			return config.Settings{}, loadErr
		}
		edit(doc, before)
		if err = doc.Save(); err == nil {
			return doc.Settings()
		}
		if !errors.Is(err, config.ErrDocumentChanged) {
			break
		}
	}
	return config.Settings{}, fmt.Errorf("save settings: %w", err)
}
