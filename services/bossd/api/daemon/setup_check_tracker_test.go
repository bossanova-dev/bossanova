package server

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"
)

func TestListTrackerChecks_BossInit_AC274901_AC274903_AC274904_AC274905(t *testing.T) {
	for _, tt := range []struct {
		name                                                                                     string
		github, working, untrusted, resolverError, missingServer, missingBase, readError, absent bool
	}{
		{name: "declared"}, {name: "absent", absent: true}, {name: "working only", working: true, absent: true},
		{name: "untrusted", untrusted: true}, {name: "github", github: true}, {name: "resolver failure", resolverError: true},
		{name: "no server", missingServer: true}, {name: "no base", missingBase: true}, {name: "git error", readError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, repos, _ := newSetupCheckTestServer(t, t.TempDir())
			repo := repos.repos[0]
			repo.IsTrusted = !tt.untrusted
			repo.DefaultBaseBranch = "main"
			if tt.missingBase {
				repo.DefaultBaseBranch = ""
			}
			fields := repoCheckResolverFields()
			server := "linear"
			if tt.missingServer {
				server = ""
			}
			fields = append(fields, domain.RepoSetupField{Key: domain.RepoSetupKeyTrackerMCPServer, Value: server})
			if tt.github {
				for i := range fields {
					if fields[i].Key == domain.RepoSetupKeyTracker {
						fields[i].Value = "github"
					}
				}
			}
			if tt.resolverError {
				fields = domain.SkillConfigSetupErrorFields("resolver broken")
			}
			resolver := &stubRepoSetupResolver{fields: fields}
			srv.repoSetup = resolver
			srv.pluginHost = plugin.New(nil, &setupCheckHostService{names: []string{"claude"}}, zerolog.Nop())
			var reads []string
			srv.setupProbes.ReadAtRef = func(_ context.Context, dir, ref, path string) ([]byte, bool, error) {
				if dir != repo.LocalPath || ref != "origin/main" {
					t.Fatalf("read %s %s", dir, ref)
				}
				reads = append(reads, path)
				if tt.readError && path == ".mcp.json" {
					return nil, false, errors.New("git reader failed")
				}
				if tt.absent {
					return nil, false, nil
				}
				if path == ".mcp.json" {
					return []byte(`{"mcpServers":{"Linear":{}}}`), true, nil
				}
				return []byte("[mcp_servers.\"linear\"]\n"), true, nil
			}
			srv.setupProbes.ReadFile = func(path string) ([]byte, error) {
				if !tt.working {
					return nil, os.ErrNotExist
				}
				if strings.HasSuffix(path, ".mcp.json") {
					return []byte(`{"mcpServers":{"linear":{}}}`), nil
				}
				return []byte("[mcp_servers.linear]\n"), nil
			}
			read := func() []*pb.SetupCheck {
				t.Helper()
				resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{RepoId: repo.ID}))
				if err != nil {
					t.Fatal(err)
				}
				return resp.Msg.Checks
			}
			first := read()
			before := *repo
			second := read()
			if !reflect.DeepEqual(*repo, before) {
				t.Fatal("repo mutated")
			}
			for _, id := range []string{"tracker-mcp-claude-code", "tracker-mcp-codex"} {
				c := findProtoCheck(t, first, id)
				if !proto.Equal(c, findProtoCheck(t, second, id)) {
					t.Fatal("checks changed across reads")
				}
				want := pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK
				switch {
				case tt.resolverError || tt.missingServer || tt.missingBase || (tt.readError && id == "tracker-mcp-claude-code"):
					want = pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED
				case tt.absent && id == "tracker-mcp-claude-code":
					want = pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING
				case tt.absent || (tt.untrusted && id == "tracker-mcp-codex"):
					want = pb.SetupCheckStatus_SETUP_CHECK_STATUS_RECOMMENDED
				}
				if tt.missingBase && !strings.Contains(c.Evidence, "no default base branch") {
					t.Errorf("missing base reason: %s", c.Evidence)
				}
				if c.Status != want {
					t.Fatalf("%s: %v want %v", id, c, want)
				}
				if want != pb.SetupCheckStatus_SETUP_CHECK_STATUS_OK && c.Fix == nil {
					t.Fatal("missing fix")
				}
				if tt.working && (!strings.Contains(c.Evidence, "working tree") || !strings.Contains(c.Fix.AgentTask, "merge")) {
					t.Fatalf("working fix=%v", c)
				}
			}
			if tt.github || tt.resolverError || tt.missingServer || tt.missingBase {
				if len(reads) != 0 {
					t.Fatalf("unexpected git reads: %v", reads)
				}
			} else if len(reads) != 4 {
				t.Fatalf("reads=%v", reads)
			}
			if len(resolver.lastReqs) != 2 {
				t.Fatalf("resolver rerun per request: %v", resolver.lastReqs)
			}
		})
	}
}

func TestUnregisteredTrackerChecks_BossInit_AC274903(t *testing.T) {
	srv, _, _ := newSetupCheckTestServer(t, t.TempDir())
	resp, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"tracker-mcp-claude-code", "tracker-mcp-codex"} {
		c := findProtoCheck(t, resp.Msg.Checks, id)
		if c.Status != pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED || !strings.Contains(c.GetFix().GetCommand(), "--register") {
			t.Fatalf("%s: %v", id, c)
		}
	}
}
