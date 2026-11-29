package skills

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type setupDecisionClientFake struct {
	setupCheckClientFake
	setSetupCheckDecision func(context.Context, *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error)
}

func (f *setupDecisionClientFake) SetSetupCheckDecision(ctx context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
	return f.setSetupCheckDecision(ctx, req)
}

func TestInitDeclineWritesAndNoOps_BossInit_AC272401(t *testing.T) {
	dir := t.TempDir()
	absDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("repo decline uses auto-starting newClient and prints scope, written path, and commit note", func(t *testing.T) {
		var gotReq *pb.SetSetupCheckDecisionRequest
		g := New(
			func(*cobra.Command) (Client, error) {
				return &setupDecisionClientFake{
					setSetupCheckDecision: func(_ context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
						gotReq = req
						return &pb.SetSetupCheckDecisionResponse{
							Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
							WrittenPath: filepath.Join(absDir, ".boss-project.json"),
							IsChanged:   true,
						}, nil
					},
				}, nil
			},
			Config{
				NewSetupCheckClient: func(*cobra.Command) (Client, error) {
					t.Fatal("read-only NewSetupCheckClient should not be called by boss init decline")
					return nil, nil
				},
			},
		)

		out, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--reason", "  We use Renovate.  ", "--dir", dir)
		if err != nil {
			t.Fatalf("boss init decline returned error %v, want exit 0", err)
		}
		if gotReq.GetCheckId() != "dependabot" ||
			gotReq.GetAction() != pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE ||
			gotReq.GetReason() != "We use Renovate." ||
			gotReq.GetWorkspacePath() != absDir {
			t.Fatalf("unexpected RPC request: %+v", gotReq)
		}
		want := "Declined dependabot (repo): wrote " + filepath.Join(absDir, ".boss-project.json") + "\n" +
			"Commit it to share the decision with your team.\n"
		if out != want {
			t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", out, want)
		}
	})

	t.Run("machine decline prints scope and written path without commit note", func(t *testing.T) {
		settingsPath := "/Users/example/.config/bossanova/settings.json"
		g := New(func(*cobra.Command) (Client, error) {
			return &setupDecisionClientFake{
				setSetupCheckDecision: func(_ context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
					if req.GetCheckId() != "gh-auth" || req.GetAction() != pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE {
						t.Fatalf("unexpected request: %+v", req)
					}
					return &pb.SetSetupCheckDecisionResponse{
						Scope:       pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE,
						WrittenPath: settingsPath,
						IsChanged:   true,
					}, nil
				},
			}, nil
		}, Config{})

		out, err := runInitSubtree(t, g, "", "init", "decline", "gh-auth", "--reason", "Offline machine", "--dir", dir)
		if err != nil {
			t.Fatalf("boss init decline: %v", err)
		}
		want := "Declined gh-auth (machine): wrote " + settingsPath + "\n"
		if out != want {
			t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", out, want)
		}
		if strings.Contains(out, "Commit") {
			t.Fatalf("machine decline should not print commit note:\n%s", out)
		}
	})

	t.Run("repeat decline no-op exits 0 and prints already declined", func(t *testing.T) {
		g := New(func(*cobra.Command) (Client, error) {
			return &setupDecisionClientFake{
				setSetupCheckDecision: func(context.Context, *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
					return &pb.SetSetupCheckDecisionResponse{
						Scope:     pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
						IsChanged: false,
					}, nil
				},
			}, nil
		}, Config{})

		out, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--reason", "We use Renovate.", "--dir", dir)
		if err != nil {
			t.Fatalf("repeat decline returned error %v, want exit 0", err)
		}
		if out != "dependabot was already declined\n" {
			t.Fatalf("output = %q, want %q", out, "dependabot was already declined\n")
		}
	})

	t.Run("--undo clears repo and machine declines", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			scope pb.SetupCheckDecisionScope
			path  string
			want  string
		}{
			{
				name:  "repo clear",
				scope: pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
				path:  filepath.Join(absDir, ".boss-project.json"),
				want:  "Cleared decline for dependabot (repo): wrote " + filepath.Join(absDir, ".boss-project.json") + "\nCommit it to share the change with your team.\n",
			},
			{
				name:  "machine clear",
				scope: pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE,
				path:  "/Users/example/.config/bossanova/settings.json",
				want:  "Cleared decline for gh-auth (machine): wrote /Users/example/.config/bossanova/settings.json\n",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				checkID := "dependabot"
				if tc.scope == pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE {
					checkID = "gh-auth"
				}
				var gotReq *pb.SetSetupCheckDecisionRequest
				g := New(func(*cobra.Command) (Client, error) {
					return &setupDecisionClientFake{
						setSetupCheckDecision: func(_ context.Context, req *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
							gotReq = req
							return &pb.SetSetupCheckDecisionResponse{
								Scope:       tc.scope,
								WrittenPath: tc.path,
								IsChanged:   true,
							}, nil
						},
					}, nil
				}, Config{})

				out, err := runInitSubtree(t, g, "", "init", "decline", checkID, "--undo", "--dir", dir)
				if err != nil {
					t.Fatalf("boss init decline --undo: %v", err)
				}
				if gotReq.GetAction() != pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR || gotReq.GetReason() != "" {
					t.Fatalf("unexpected request: %+v", gotReq)
				}
				if out != tc.want {
					t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", out, tc.want)
				}
			})
		}
	})

	t.Run("--undo no-op exits 0 and prints was not declined", func(t *testing.T) {
		g := New(func(*cobra.Command) (Client, error) {
			return &setupDecisionClientFake{
				setSetupCheckDecision: func(context.Context, *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
					return &pb.SetSetupCheckDecisionResponse{
						Scope:     pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO,
						IsChanged: false,
					}, nil
				},
			}, nil
		}, Config{})

		out, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--undo", "--dir", dir)
		if err != nil {
			t.Fatalf("--undo no-op returned error %v, want exit 0", err)
		}
		if out != "dependabot was not declined\n" {
			t.Fatalf("output = %q, want %q", out, "dependabot was not declined\n")
		}
	})
}

func TestInitDeclineValidationAndErrors_BossInit_AC272403(t *testing.T) {
	dir := t.TempDir()

	t.Run("usage errors fail before dialing client", func(t *testing.T) {
		g := New(func(*cobra.Command) (Client, error) {
			t.Fatal("client should not be dialed on usage error")
			return nil, nil
		}, Config{})

		if _, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--dir", dir); err == nil || !strings.Contains(err.Error(), "--reason") {
			t.Fatalf("missing --reason: err = %v, want error mentioning --reason", err)
		}
		if _, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--reason", "   ", "--dir", dir); err == nil || !strings.Contains(err.Error(), "--reason") {
			t.Fatalf("whitespace --reason: err = %v, want error mentioning --reason", err)
		}
		if _, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--undo", "--reason", "not allowed", "--dir", dir); err == nil || !strings.Contains(err.Error(), "--undo") {
			t.Fatalf("--reason with --undo: err = %v, want error mentioning --undo", err)
		}
		if _, err := runInitSubtree(t, g, "", "init", "decline"); err == nil {
			t.Fatal("missing check-id argument: expected error, got nil")
		}
		if _, err := runInitSubtree(t, g, "", "init", "decline", "a", "b", "--reason", "x"); err == nil {
			t.Fatal("extra positional argument: expected error, got nil")
		}
	})

	t.Run("RPC FailedPrecondition surfaces daemon message with non-zero exit", func(t *testing.T) {
		g := New(func(*cobra.Command) (Client, error) {
			return &setupDecisionClientFake{
				setSetupCheckDecision: func(context.Context, *pb.SetSetupCheckDecisionRequest) (*pb.SetSetupCheckDecisionResponse, error) {
					return nil, rpcerr.New(rpcerr.FailedPrecondition, errors.New("refusing to rewrite .boss-project.json without dropping content: unknown key"))
				},
			}, nil
		}, Config{})

		_, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--reason", "We use Renovate.", "--dir", dir)
		if err == nil || !strings.Contains(err.Error(), "unknown key") {
			t.Fatalf("err = %v, want FailedPrecondition message", err)
		}
	})

	t.Run("client without SetupDecisionClient fails clearly", func(t *testing.T) {
		g := New(func(*cobra.Command) (Client, error) {
			return &setupCheckClientFake{}, nil
		}, Config{})

		_, err := runInitSubtree(t, g, "", "init", "decline", "dependabot", "--reason", "We use Renovate.", "--dir", dir)
		if err == nil || !strings.Contains(err.Error(), "does not support setup check decisions") {
			t.Fatalf("err = %v, want unsupported client error", err)
		}
	})
}
