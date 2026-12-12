package repo

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/adapter/cloudrpc"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	daemonrpc "github.com/recurser/boss/internal/adapter/daemonrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// repoUpdateSubcommand returns a fresh `boss repo update` command from the real
// newTestGroup().RepoCommand() tree, so the test exercises the registered flag set.
func repoUpdateSubcommand(t *testing.T) *cobra.Command {
	t.Helper()
	for _, sub := range newTestGroup().RepoCommand().Commands() {
		if sub.Name() == "update" {
			return sub
		}
	}
	t.Fatal("newTestGroup().RepoCommand() has no update subcommand")
	return nil
}

func TestRepoUpdateWorktreeBaseDirFlag_Repos_AC6(t *testing.T) {
	t.Parallel()

	t.Run("flag is registered", func(t *testing.T) {
		t.Parallel()
		if repoUpdateSubcommand(t).Flags().Lookup("worktree-base-dir") == nil {
			t.Fatal("boss repo update has no --worktree-base-dir flag")
		}
	})

	t.Run("flag maps onto the request", func(t *testing.T) {
		t.Parallel()
		cmd := repoUpdateSubcommand(t)
		if err := cmd.Flags().Parse([]string{"--worktree-base-dir", "/abs/dir"}); err != nil {
			t.Fatalf("parse flags: %v", err)
		}
		req, err := buildRepoUpdateRequest(cmd, "repo-1")
		if err != nil {
			t.Fatalf("buildRepoUpdateRequest() error = %v", err)
		}
		if req.GetId() != "repo-1" {
			t.Fatalf("Id = %q, want repo-1", req.GetId())
		}
		if req.WorktreeBaseDir == nil || req.GetWorktreeBaseDir() != "/abs/dir" {
			t.Fatalf("WorktreeBaseDir = %v, want /abs/dir", req.WorktreeBaseDir)
		}
	})

	t.Run("unset flag leaves the field nil", func(t *testing.T) {
		t.Parallel()
		cmd := repoUpdateSubcommand(t)
		if err := cmd.Flags().Parse([]string{"--name", "renamed"}); err != nil {
			t.Fatalf("parse flags: %v", err)
		}
		req, err := buildRepoUpdateRequest(cmd, "repo-1")
		if err != nil {
			t.Fatalf("buildRepoUpdateRequest() error = %v", err)
		}
		if req.WorktreeBaseDir != nil {
			t.Fatalf("WorktreeBaseDir = %q, want nil", req.GetWorktreeBaseDir())
		}
	})

	t.Run("no flags still errors and names the new flag", func(t *testing.T) {
		t.Parallel()
		_, err := buildRepoUpdateRequest(repoUpdateSubcommand(t), "repo-1")
		if err == nil {
			t.Fatal("buildRepoUpdateRequest() error = nil, want no-flags error")
		}
		if !strings.Contains(err.Error(), "boss repo show repo-1") {
			t.Fatalf("error = %v, want it to point at boss repo show repo-1", err)
		}
	})
}

// TestRepoUpdateTrustedFlag pins `boss repo update --trusted=<bool>` (BOS-1562):
// both values map onto the request, and an unset flag leaves trust alone.
func TestRepoUpdateTrustedFlag(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want *bool
	}{
		{args: []string{"--trusted"}, want: ptrBool(true)},
		{args: []string{"--trusted=true"}, want: ptrBool(true)},
		{args: []string{"--trusted=false"}, want: ptrBool(false)},
		{args: []string{"--name", "renamed"}, want: nil},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			t.Parallel()
			cmd := repoUpdateSubcommand(t)
			if err := cmd.Flags().Parse(tc.args); err != nil {
				t.Fatalf("parse flags: %v", err)
			}
			req, err := buildRepoUpdateRequest(cmd, "repo-1")
			if err != nil {
				t.Fatalf("buildRepoUpdateRequest() error = %v", err)
			}
			switch {
			case tc.want == nil && req.IsTrusted != nil:
				t.Fatalf("IsTrusted = %v, want unset", *req.IsTrusted)
			case tc.want != nil && (req.IsTrusted == nil || *req.IsTrusted != *tc.want):
				t.Fatalf("IsTrusted = %v, want %v", req.IsTrusted, *tc.want)
			}
		})
	}
}

func ptrBool(v bool) *bool { return &v }

// TestPrintUpdatedRepoOmitsTrustForRemoteClient: the cloud proxy carries no
// repo trust, so a remote update's repo always decodes as untrusted. Printing
// "Trusted: false" for it would misreport a trusted repo; a local update,
// which does see trust, still prints it.
func TestPrintUpdatedRepoOmitsTrustForRemoteClient(t *testing.T) {
	t.Parallel()
	repo := &pb.Repo{Id: "repo-1", DisplayName: "r", IsTrusted: true}

	var remote bytes.Buffer
	printUpdatedRepo(&remote, cloudrpc.NewRemote("https://bosso.invalid", "token", nil), repo)
	if strings.Contains(remote.String(), "Trusted") {
		t.Fatalf("remote repo update printed a trust line it cannot see:\n%s", remote.String())
	}

	var local bytes.Buffer
	printUpdatedRepo(&local, daemonrpc.NewLocalWithToken(filepath.Join(t.TempDir(), "bossd.sock"), ""), repo)
	if !strings.Contains(local.String(), "Trusted:                true") {
		t.Fatalf("local repo update did not print its trust:\n%s", local.String())
	}
}

// originClient serves `boss repo update` with a canned origin refresh and
// records every call; unimplemented methods panic through the nil Client.
type originClient struct {
	Client
	refreshResp *pb.RefreshRepoOriginResponse
	refreshErr  error
	moveResp    *pb.MoveRepoResponse
	moveErr     error
	calls       []string
}

func (c *originClient) MoveRepo(_ context.Context, id, path string) (*pb.MoveRepoResponse, error) {
	c.calls = append(c.calls, "move:"+id+":"+path)
	return c.moveResp, c.moveErr
}

func (c *originClient) RefreshRepoOrigin(_ context.Context, id string) (*pb.RefreshRepoOriginResponse, error) {
	c.calls = append(c.calls, "refresh:"+id)
	return c.refreshResp, c.refreshErr
}

func (c *originClient) UpdateRepo(_ context.Context, req *pb.UpdateRepoRequest) (*pb.Repo, error) {
	c.calls = append(c.calls, "update:"+req.GetId())
	return &pb.Repo{Id: req.GetId(), DisplayName: req.GetDisplayName()}, nil
}

func runRepoUpdateWith(t *testing.T, client Client, args ...string) (string, error) {
	t.Helper()
	g := New(func(*cobra.Command) (Client, error) { return client, nil }, Options{})
	var update *cobra.Command
	for _, sub := range g.RepoCommand().Commands() {
		if sub.Name() == "update" {
			update = sub
		}
	}
	var out bytes.Buffer
	update.SetOut(&out)
	if err := update.Flags().Parse(args); err != nil {
		t.Fatalf("parse flags: %v", err)
	}
	err := update.RunE(update, []string{"repo-1"})
	return out.String(), err
}

func TestRepoUpdateRefreshOrigin(t *testing.T) {
	t.Parallel()
	const (
		stale   = "https://github.com/old-owner/repo.git"
		renamed = "https://github.com/new-owner/repo.git"
	)

	t.Run("prints the old and new origin", func(t *testing.T) {
		t.Parallel()
		client := &originClient{refreshResp: &pb.RefreshRepoOriginResponse{Repo: &pb.Repo{Id: "repo-1", OriginUrl: renamed}, PreviousOriginUrl: stale}}
		out, err := runRepoUpdateWith(t, client, "--refresh-origin")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "Old origin: "+stale) || !strings.Contains(out, "New origin: "+renamed) {
			t.Fatalf("output does not name both origins:\n%s", out)
		}
		if strings.Join(client.calls, ",") != "refresh:repo-1" {
			t.Fatalf("calls = %v, want one refresh and no settings update", client.calls)
		}
	})

	t.Run("reports an origin that already matched", func(t *testing.T) {
		t.Parallel()
		client := &originClient{refreshResp: &pb.RefreshRepoOriginResponse{Repo: &pb.Repo{Id: "repo-1", OriginUrl: renamed}, PreviousOriginUrl: renamed}}
		out, err := runRepoUpdateWith(t, client, "--refresh-origin")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "Origin unchanged: "+renamed) {
			t.Fatalf("output = %q, want the unchanged origin", out)
		}
	})

	t.Run("refreshes before applying other settings", func(t *testing.T) {
		t.Parallel()
		client := &originClient{refreshResp: &pb.RefreshRepoOriginResponse{Repo: &pb.Repo{Id: "repo-1", OriginUrl: renamed}, PreviousOriginUrl: stale}}
		if _, err := runRepoUpdateWith(t, client, "--refresh-origin", "--name", "renamed"); err != nil {
			t.Fatal(err)
		}
		if strings.Join(client.calls, ",") != "refresh:repo-1,update:repo-1" {
			t.Fatalf("calls = %v, want refresh then update", client.calls)
		}
	})

	t.Run("a failed refresh applies nothing", func(t *testing.T) {
		t.Parallel()
		client := &originClient{refreshErr: errors.New("no origin remote")}
		_, err := runRepoUpdateWith(t, client, "--refresh-origin", "--name", "renamed")
		if err == nil || !strings.Contains(err.Error(), "no origin remote") {
			t.Fatalf("err = %v, want the refresh error", err)
		}
		if strings.Join(client.calls, ",") != "refresh:repo-1" {
			t.Fatalf("calls = %v, want no settings update after a failed refresh", client.calls)
		}
	})

	t.Run("refresh-origin=false alone is no flag", func(t *testing.T) {
		t.Parallel()
		cmd := repoUpdateSubcommand(t)
		if err := cmd.Flags().Parse([]string{"--refresh-origin=false"}); err != nil {
			t.Fatal(err)
		}
		if _, err := buildRepoUpdateRequest(cmd, "repo-1"); err == nil {
			t.Fatal("buildRepoUpdateRequest() error = nil, want no-flags error")
		}
	})

	t.Run("remote client refuses before any RPC", func(t *testing.T) {
		t.Parallel()
		_, err := cloudrpc.NewRemote("https://bosso.invalid", "token", nil).RefreshRepoOrigin(context.Background(), "repo-1")
		if connect.CodeOf(err) != connect.CodeUnimplemented || !strings.Contains(err.Error(), "local daemon") {
			t.Fatalf("err = %v, want the local-only refusal", err)
		}
	})
}

func TestRepoUpdatePath_Repos_AC298401(t *testing.T) {
	t.Parallel()
	moved := &pb.MoveRepoResponse{
		Repo:                  &pb.Repo{Id: "repo-1", LocalPath: "/new/widget"},
		PreviousLocalPath:     "/old/widget",
		RepairedWorktreePaths: []string{"/wt/one"},
		FailedWorktreeRepairs: []*pb.WorktreeRepairFailure{{WorktreePath: "/wt/two", Reason: "permission denied"}},
		RepointedSessionIds:   []string{"sess-1"},
	}

	t.Run("expands ~ and relative paths before the RPC", func(t *testing.T) {
		t.Parallel()
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		for arg, want := range map[string]string{
			"~/Code/widget": filepath.Join(home, "Code", "widget"),
			"widget":        filepath.Join(cwd, "widget"),
			"/abs/widget/":  "/abs/widget",
		} {
			client := &originClient{moveResp: moved}
			if _, err := runRepoUpdateWith(t, client, "--path", arg); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(client.calls, ","); got != "move:repo-1:"+want {
				t.Errorf("--path %s: calls = %v, want one move to %s", arg, got, want)
			}
		}
	})

	t.Run("prints the old and new path and each worktree outcome", func(t *testing.T) {
		t.Parallel()
		out, err := runRepoUpdateWith(t, &originClient{moveResp: moved}, "--path", "/new/widget")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Old path: /old/widget", "New path: /new/widget", "/wt/one", "/wt/two: permission denied", "new path: 1"} {
			if !strings.Contains(out, want) {
				t.Errorf("output does not contain %q:\n%s", want, out)
			}
		}
	})

	t.Run("reports an unchanged path", func(t *testing.T) {
		t.Parallel()
		same := &pb.MoveRepoResponse{Repo: &pb.Repo{Id: "repo-1", LocalPath: "/new/widget"}, PreviousLocalPath: "/new/widget"}
		out, err := runRepoUpdateWith(t, &originClient{moveResp: same}, "--path", "/new/widget")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "Path unchanged: /new/widget") || strings.Contains(out, "Old path") {
			t.Fatalf("output = %q, want only the unchanged path", out)
		}
	})

	t.Run("moves before refreshing the origin and applying settings", func(t *testing.T) {
		t.Parallel()
		client := &originClient{moveResp: moved, refreshResp: &pb.RefreshRepoOriginResponse{Repo: &pb.Repo{Id: "repo-1"}}}
		if _, err := runRepoUpdateWith(t, client, "--name", "renamed", "--refresh-origin", "--path", "/new/widget"); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(client.calls, ","); got != "move:repo-1:/new/widget,refresh:repo-1,update:repo-1" {
			t.Fatalf("calls = %v, want move, refresh, then update", got)
		}
	})

	t.Run("a failed move applies nothing", func(t *testing.T) {
		t.Parallel()
		client := &originClient{moveErr: errors.New("different origin")}
		_, err := runRepoUpdateWith(t, client, "--path", "/new/widget", "--name", "renamed")
		if err == nil || !strings.Contains(err.Error(), "different origin") {
			t.Fatalf("err = %v, want the move error", err)
		}
		if got := strings.Join(client.calls, ","); got != "move:repo-1:/new/widget" {
			t.Fatalf("calls = %v, want no settings update after a failed move", got)
		}
	})

	t.Run("an empty path is refused before any RPC", func(t *testing.T) {
		t.Parallel()
		client := &originClient{}
		if _, err := runRepoUpdateWith(t, client, "--path", ""); err == nil {
			t.Fatal("err = nil, want an empty --path refused")
		}
		if len(client.calls) != 0 {
			t.Fatalf("calls = %v, want none", client.calls)
		}
	})

	t.Run("remote client refuses before any RPC", func(t *testing.T) {
		t.Parallel()
		_, err := cloudrpc.NewRemote("https://bosso.invalid", "token", nil).MoveRepo(context.Background(), "repo-1", "/new/widget")
		if connect.CodeOf(err) != connect.CodeUnimplemented || !strings.Contains(err.Error(), "local daemon") {
			t.Fatalf("err = %v, want the local-only refusal", err)
		}
	})
}
