package agent

import (
	"maps"
	"slices"
	"sync"
)

// Clients holds the client of every loaded agent runner by plugin name. The
// daemon hands one Clients to every part that talks to agents, so an agent
// added or removed while it runs reaches them all at once. A nil Clients holds
// none.
type Clients struct {
	mu     sync.RWMutex
	byName map[string]RunnerClient
}

// NewClients returns a Clients holding a copy of byName.
func NewClients(byName map[string]RunnerClient) *Clients {
	c := &Clients{byName: maps.Clone(byName)}
	if c.byName == nil {
		c.byName = map[string]RunnerClient{}
	}
	return c
}

// Lookup returns the named agent's client and whether it is loaded.
func (c *Clients) Lookup(name string) (RunnerClient, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	client, ok := c.byName[name]
	return client, ok
}

// Client returns the named agent's client, or nil.
func (c *Clients) Client(name string) RunnerClient {
	client, _ := c.Lookup(name)
	return client
}

// Names returns the loaded agents, sorted.
func (c *Clients) Names() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Sorted(maps.Keys(c.byName))
}

// Len returns how many agents are loaded.
func (c *Clients) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.byName)
}

// Set adds the named agent, or replaces its client.
func (c *Clients) Set(name string, client RunnerClient) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byName[name] = client
}

// Delete takes the named agent away.
func (c *Clients) Delete(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byName, name)
}
