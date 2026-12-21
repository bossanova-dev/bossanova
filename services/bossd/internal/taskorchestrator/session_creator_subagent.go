package taskorchestrator

import (
	"context"

	"github.com/recurser/bossalib/models"
)

// RepoSubagentBinder resolves the subagent pool a task-created session gets
// from its repo's default, the unattended counterpart of the default the
// interactive create path applies. It never fails: a repo with no default, an
// agent that takes no pool, or a default that cannot be applied all return the
// zero binding, so a default can never stop a scheduled run from starting.
// mainAccountID is the rotation account already bound to the session ("" when
// unbound). Kept as a narrow local interface, like DefaultAgentAccountResolver,
// so taskorchestrator does not import the daemon API package that owns the pool
// checks; cmd wires the daemon Server's implementation in.
type RepoSubagentBinder interface {
	DefaultSubagentBinding(ctx context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding
}

// RepoSubagentBinderFunc adapts a function to RepoSubagentBinder.
type RepoSubagentBinderFunc func(ctx context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding

// DefaultSubagentBinding calls f.
func (f RepoSubagentBinderFunc) DefaultSubagentBinding(ctx context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding {
	return f(ctx, repoID, agentName, mainAccountID, model)
}

// SessionCreatorOption configures optional collaborators of a session creator.
type SessionCreatorOption func(*lifecycleSessionCreator)

// WithRepoSubagentBinder makes task-created sessions inherit their repo's
// default subagent pool. A nil binder leaves them on the main agent's pool.
func WithRepoSubagentBinder(b RepoSubagentBinder) SessionCreatorOption {
	return func(c *lifecycleSessionCreator) { c.subagentBinder = b }
}

// defaultSubagentBinding is the repo-default binding for a session about to be
// created, or the zero binding when no binder is wired.
func (c *lifecycleSessionCreator) defaultSubagentBinding(ctx context.Context, repoID, agentName string, accountID *string, model string) models.SubagentBinding {
	if c.subagentBinder == nil {
		return models.SubagentBinding{}
	}
	mainAccountID := ""
	if accountID != nil {
		mainAccountID = *accountID
	}
	return c.subagentBinder.DefaultSubagentBinding(ctx, repoID, agentName, mainAccountID, model)
}
