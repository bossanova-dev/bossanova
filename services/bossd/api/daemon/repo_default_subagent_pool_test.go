package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	dbpkg "github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// TestUpdateRepo_DefaultSubagentPool: a pool the daemon has is stored and read
// back, an update that leaves the field out keeps it, an unknown pool is
// refused with the list of pools and changes nothing, and both "" and
// "anthropic" clear it.
func TestUpdateRepo_DefaultSubagentPool(t *testing.T) {
	f := newPoolFixture(t)
	store := dbpkg.NewRepoStore(setupServerTestDB(t))
	f.srv.repos = store
	id := newRepoWithLinear(t, store, "")
	ctx := context.Background()
	set := func(pool string) (*connect.Response[pb.UpdateRepoResponse], error) {
		return f.srv.UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: id, DefaultSubagentPool: &pool}))
	}
	stored := func() string {
		t.Helper()
		got, err := store.Get(ctx, id)
		if err != nil {
			t.Fatalf("get repo: %v", err)
		}
		return got.DefaultSubagentPool
	}

	resp, err := set("zai")
	if err != nil {
		t.Fatalf("set zai: %v", err)
	}
	if resp.Msg.Repo.GetDefaultSubagentPool() != "zai" || stored() != "zai" {
		t.Fatalf("after set: response %q, stored %q; want zai", resp.Msg.Repo.GetDefaultSubagentPool(), stored())
	}

	trusted := true
	if _, err := f.srv.UpdateRepo(ctx, connect.NewRequest(&pb.UpdateRepoRequest{Id: id, IsTrusted: &trusted})); err != nil {
		t.Fatalf("update another field: %v", err)
	}
	if stored() != "zai" {
		t.Fatalf("an update that left the pool out changed it to %q", stored())
	}

	_, err = set("nope")
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "existing pools: deepseek, zai, anthropic") {
		t.Fatalf("unknown pool: %v, want InvalidArgument listing the pools", err)
	}
	if stored() != "zai" {
		t.Fatalf("a refused pool changed the stored default to %q", stored())
	}

	for _, clear := range []string{"", models.AnthropicPool} {
		if _, err := set("deepseek"); err != nil {
			t.Fatalf("set deepseek: %v", err)
		}
		if _, err := set(clear); err != nil {
			t.Fatalf("set %q: %v", clear, err)
		}
		if stored() != "" {
			t.Fatalf("setting %q left the default at %q, want it cleared", clear, stored())
		}
	}
}

// TestResolveNewSessionSubagent: a request that names no subagent pool gets the
// repo's default; a request that names one, including the empty "main pool",
// is honored exactly; a default that cannot be applied never blocks the session
// but an explicit pool that cannot be applied still refuses it.
func TestResolveNewSessionSubagent(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	repo := func(pool string) *domain.Repo { return &domain.Repo{ID: "r1", DefaultSubagentPool: pool} }
	unset := &pb.CreateSessionRequest{}
	named := func(pool string) *pb.CreateSessionRequest { return &pb.CreateSessionRequest{SubagentPool: &pool} }
	zai := models.SubagentBinding{Pool: "zai", AccountID: f.zai.Id, Model: "glm-5.1"}

	t.Run("unset request takes the repo default", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", f.anthropic.Id, unset)
		if err != nil || got != zai {
			t.Fatalf("binding = %+v, %v; want %+v", got, err, zai)
		}
	})
	t.Run("unset request with no default binds nothing", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo(""), "claude", f.anthropic.Id, unset)
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none", got, err)
		}
	})
	t.Run("an explicit empty pool beats the default", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", f.anthropic.Id, named(""))
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none", got, err)
		}
	})
	t.Run("an explicit pool beats the default", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", f.anthropic.Id, named("deepseek"))
		want := models.SubagentBinding{Pool: "deepseek", AccountID: f.deepseek.Id, Model: "deepseek-chat"}
		if err != nil || got != want {
			t.Fatalf("binding = %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("a default naming a removed pool creates the session unbound", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("gone"), "claude", f.anthropic.Id, unset)
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none and no error", got, err)
		}
	})
	t.Run("a default whose pool has no usable key creates the session unbound", func(t *testing.T) {
		g := newPoolFixture(t)
		disabled := domain.AgentAccountStatusDisabled
		if _, err := g.srv.accounts.Update(ctx, g.zai.Id, domain.UpdateAgentAccountParams{Status: &disabled}); err != nil {
			t.Fatalf("disable the pool's only key: %v", err)
		}
		got, err := g.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", g.anthropic.Id, unset)
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none and no error", got, err)
		}
	})
	t.Run("a default that collides with the main pool creates the session unbound", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", f.zai.Id, unset)
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none and no error", got, err)
		}
	})
	t.Run("an explicit pool that cannot apply still refuses", func(t *testing.T) {
		_, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "claude", f.anthropic.Id, named("gone"))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("err = %v, want InvalidArgument", err)
		}
		_, err = f.srv.resolveNewSessionSubagent(ctx, repo(""), "claude", f.zai.Id, named("zai"))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("explicit collision err = %v, want InvalidArgument", err)
		}
	})
	t.Run("a Codex session's children follow the default", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "codex", "", unset)
		if err != nil || got != (models.SubagentBinding{Pool: "zai"}) {
			t.Fatalf("binding = %+v, %v; want the pool alone", got, err)
		}
	})
	t.Run("an agent without subagent pools ignores the default", func(t *testing.T) {
		got, err := f.srv.resolveNewSessionSubagent(ctx, repo("zai"), "opencode", "", unset)
		if err != nil || got.IsSet() {
			t.Fatalf("binding = %+v, %v; want none and no error", got, err)
		}
	})
}

// TestDefaultSubagentBinding: an unattended creator that names only a repo id
// gets that repo's default pool; a repo it cannot read, a repo with no default
// and a default that cannot be applied all give the zero binding, never an error.
func TestDefaultSubagentBinding(t *testing.T) {
	f := newPoolFixture(t)
	store := dbpkg.NewRepoStore(setupServerTestDB(t))
	f.srv.repos = store
	ctx := context.Background()
	repoID := newRepoWithLinear(t, store, "")
	setDefault := func(pool string) {
		t.Helper()
		if _, err := store.Update(ctx, repoID, dbpkg.UpdateRepoParams{DefaultSubagentPool: &pool}); err != nil {
			t.Fatalf("set default %q: %v", pool, err)
		}
	}

	if got := f.srv.DefaultSubagentBinding(ctx, repoID, "claude", f.anthropic.Id, ""); got.IsSet() {
		t.Fatalf("repo with no default: binding = %+v, want none", got)
	}
	setDefault("zai")
	want := models.SubagentBinding{Pool: "zai", AccountID: f.zai.Id, Model: "glm-5.1"}
	if got := f.srv.DefaultSubagentBinding(ctx, repoID, "claude", f.anthropic.Id, ""); got != want {
		t.Fatalf("binding = %+v, want %+v", got, want)
	}
	if got := f.srv.DefaultSubagentBinding(ctx, repoID, "claude", f.zai.Id, ""); got.IsSet() {
		t.Fatalf("default colliding with the main pool: binding = %+v, want none", got)
	}
	if got := f.srv.DefaultSubagentBinding(ctx, "no-such-repo", "claude", f.anthropic.Id, ""); got.IsSet() {
		t.Fatalf("unknown repo: binding = %+v, want none", got)
	}
	setDefault("gone")
	if got := f.srv.DefaultSubagentBinding(ctx, repoID, "claude", f.anthropic.Id, ""); got.IsSet() {
		t.Fatalf("removed pool: binding = %+v, want none", got)
	}
}
