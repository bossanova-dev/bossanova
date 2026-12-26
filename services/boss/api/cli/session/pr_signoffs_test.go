package session

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/prverdict"
	"github.com/recurser/boss/internal/domain/rpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func reviewSession(id string, pr int32, origin, title string, att *pb.SessionAttention) *pb.Session {
	s := &pb.Session{
		Id:            id,
		Title:         title,
		RepoOriginUrl: origin,
		Attention:     att,
	}
	if pr > 0 {
		s.PrNumber = &pr
	}
	return s
}

func TestPRSignOffs_Sessions_AC280702(t *testing.T) {
	now := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	fixedNow := func() time.Time { return now }

	t.Run("lists only live REVIEW sessions oldest first with human table and json rows", func(t *testing.T) {
		archived := reviewSession("s-archived", 4401, originA, "Archived review", &pb.SessionAttention{
			Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ParkLabel: "high: UI",
			Since:     timestamppb.New(now.Add(-5 * time.Hour)),
		})
		archived.ArchivedAt = timestamppb.New(now.Add(-time.Hour))

		codeFallback := reviewSession("s-codes", 4485, originA, "", &pb.SessionAttention{
			Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ParkCodes: []string{"human-review:ui", "human-review:database"},
			Since:     timestamppb.New(now.Add(-20 * time.Second)),
		})
		codeFallback.BranchName = "feat/codes"

		rawCodeFallback := reviewSession("s-raw-codes", 4486, originA, "Waiting codes only", &pb.SessionAttention{
			Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ParkCodes: []string{"stack-busy"},
			Since:     timestamppb.New(now.Add(-10 * time.Second)),
		})

		sessions := []*pb.Session{
			reviewSession("s-mid", 4482, originA, "Add feature B", &pb.SessionAttention{
				Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
				ParkLabel: "moderate: UI",
				Asks:      []string{"UI"},
				ParkCodes: []string{"human-review:ui"},
				Since:     timestamppb.New(now.Add(-75 * time.Minute)),
			}),
			reviewSession("s-fix", 4410, originA, "Broken CI", &pb.SessionAttention{
				Kind:     pb.AttentionKind_ATTENTION_KIND_FIX,
				Sentence: "CI failed",
				Since:    timestamppb.New(now.Add(-10 * time.Hour)),
			}),
			reviewSession("s-question", 4411, originA, "Needs answer", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_QUESTION,
				Since: timestamppb.New(now.Add(-9 * time.Hour)),
			}),
			reviewSession("s-merge", 4412, originA, "Ready to merge", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_MERGE,
				Since: timestamppb.New(now.Add(-8 * time.Hour)),
			}),
			reviewSession("s-in-progress", 4413, originA, "Building", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS,
				Since: timestamppb.New(now.Add(-7 * time.Hour)),
			}),
			reviewSession("s-done", 4414, originA, "Merged", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_DONE,
				Since: timestamppb.New(now.Add(-6 * time.Hour)),
			}),
			reviewSession("s-nil-att", 4415, originA, "No attention", nil),
			archived,
			reviewSession("s-missing-since", 4490, originA, "", &pb.SessionAttention{
				Kind:     pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Sentence: "Review before merging.",
			}),
			reviewSession("s-old", 4479, originA, "Fix auth flow", &pb.SessionAttention{
				Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
				ParkLabel: "high: Agent rules",
				Since:     timestamppb.New(now.Add(-(51*time.Hour + 10*time.Minute))),
			}),
			reviewSession("s-new", 4484, originB, "Update schema", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Asks:  []string{"Database", "Security"},
				Since: timestamppb.New(now.Add(-12 * time.Minute)),
			}),
			codeFallback,
			rawCodeFallback,
			reviewSession("s-no-pr", 0, originA, "Future clock PR-less", &pb.SessionAttention{
				Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
				ParkLabel: "low: Docs",
				Since:     timestamppb.New(now.Add(5 * time.Minute)),
			}),
		}

		cmd, out := prTestCmd(false)
		err := prSignOffs(context.Background(), cmd, &prFake{sessions: sessions}, prSignOffsOptions{now: fixedNow})
		if err != nil {
			t.Fatalf("prSignOffs human: %v", err)
		}
		got := out.String()
		for _, header := range []string{"PR", "TITLE", "PARK", "WAIT", "APPROVE"} {
			if !strings.Contains(got, header) {
				t.Errorf("table missing header %q:\n%s", header, got)
			}
		}
		orderedTokens := []string{
			"#4479",
			"#4482",
			"#4484",
			"#4485",
			"#4486",
			"Future clock PR-less",
			"#4490",
		}
		prevIdx := -1
		for _, tok := range orderedTokens {
			idx := strings.Index(got, tok)
			if idx < 0 {
				t.Fatalf("table missing %q:\n%s", tok, got)
			}
			if idx <= prevIdx {
				t.Errorf("expected %q after previous row in oldest-first order:\n%s", tok, got)
			}
			prevIdx = idx
		}
		for _, want := range []string{
			"Fix auth flow", "high: Agent rules", "2d 3h", "boss pr approve 4479 --repo acme/app",
			"Add feature B", "moderate: UI", "1h 15m", "boss pr approve 4482 --repo acme/app",
			"Update schema", "Database, Security", "12m", "boss pr approve 4484 --repo other/app",
			"feat/codes", "database migration, UI change", "<1m", "boss pr approve 4485 --repo acme/app",
			"Waiting codes only", "stack-busy", "boss pr approve 4486 --repo acme/app",
			"s-missing-since", "Review before merging.", "boss pr approve 4490 --repo acme/app",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("table missing %q:\n%s", want, got)
			}
		}
		for _, forbidden := range []string{"#4401", "#4410", "#4411", "#4412", "#4413", "#4414", "#4415", "Broken CI", "Archived review"} {
			if strings.Contains(got, forbidden) {
				t.Errorf("table unexpectedly included %q:\n%s", forbidden, got)
			}
		}

		jcmd, jout := prTestCmd(true)
		err = prSignOffs(context.Background(), jcmd, &prFake{sessions: sessions}, prSignOffsOptions{asJSON: true, now: fixedNow})
		if err != nil {
			t.Fatalf("prSignOffs json: %v", err)
		}
		var env prSignOffsJSON
		if err := json.Unmarshal(jout.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal json: %v\n%s", err, jout.String())
		}
		if len(env.SignOffs) != 7 {
			t.Fatalf("len(sign_offs) = %d, want 7: %+v", len(env.SignOffs), env.SignOffs)
		}

		first := env.SignOffs[0]
		if first.PR != 4479 || first.Repo != "acme/app" || first.SessionID != "s-old" ||
			first.Title != "Fix auth flow" || first.Park != "high: Agent rules" ||
			first.ParkLabel != "high: Agent rules" || first.Wait != "2d 3h" ||
			first.WaitSeconds != int64((51*time.Hour+10*time.Minute)/time.Second) ||
			first.ApproveCommand != "boss pr approve 4479 --repo acme/app" || first.Since == "" {
			t.Errorf("first row = %+v", first)
		}

		second := env.SignOffs[1]
		if second.PR != 4482 || second.Wait != "1h 15m" || len(second.Asks) != 1 || second.Asks[0] != "UI" ||
			len(second.ParkCodes) != 1 || second.ParkCodes[0] != "human-review:ui" {
			t.Errorf("second row = %+v", second)
		}

		third := env.SignOffs[2]
		if third.PR != 4484 || third.Repo != "other/app" || third.Park != "Database, Security" || third.Wait != "12m" {
			t.Errorf("third row = %+v", third)
		}

		fourth := env.SignOffs[3]
		if fourth.PR != 4485 || fourth.Title != "feat/codes" || fourth.Park != "database migration, UI change" ||
			fourth.Wait != "<1m" || fourth.WaitSeconds != 20 {
			t.Errorf("fourth row = %+v", fourth)
		}

		fifth := env.SignOffs[4]
		if fifth.PR != 4486 || fifth.Park != "stack-busy" {
			t.Errorf("fifth row = %+v", fifth)
		}

		sixth := env.SignOffs[5]
		if sixth.PR != 0 || sixth.SessionID != "s-no-pr" || sixth.Wait != "<1m" || sixth.WaitSeconds != 0 || sixth.ApproveCommand != "" {
			t.Errorf("sixth row (future clock, no PR) = %+v", sixth)
		}

		last := env.SignOffs[6]
		if last.PR != 4490 || last.Title != "s-missing-since" || last.Park != "Review before merging." ||
			last.Since != "" || last.Wait != "" || last.WaitSeconds != 0 || last.ApproveCommand != "boss pr approve 4490 --repo acme/app" {
			t.Errorf("last row (missing since) = %+v", last)
		}
	})

	t.Run("tie-breakers order equal since by lower PR number then session id", func(t *testing.T) {
		sameSince := timestamppb.New(now.Add(-30 * time.Minute))
		sessions := []*pb.Session{
			reviewSession("s-z", 20, originA, "PR 20", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Since: sameSince}),
			reviewSession("s-b", 10, originA, "PR 10 B", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Since: sameSince}),
			reviewSession("s-a", 10, originA, "PR 10 A", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Since: sameSince}),
		}
		cmd, out := prTestCmd(true)
		if err := prSignOffs(context.Background(), cmd, &prFake{sessions: sessions}, prSignOffsOptions{asJSON: true, now: fixedNow}); err != nil {
			t.Fatalf("prSignOffs: %v", err)
		}
		var env prSignOffsJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		gotIDs := []string{env.SignOffs[0].SessionID, env.SignOffs[1].SessionID, env.SignOffs[2].SessionID}
		wantIDs := []string{"s-a", "s-b", "s-z"}
		for i := range wantIDs {
			if gotIDs[i] != wantIDs[i] {
				t.Fatalf("order = %v, want %v", gotIDs, wantIDs)
			}
		}
	})

	t.Run("repo flag filters case-insensitively to one repository", func(t *testing.T) {
		sessions := []*pb.Session{
			reviewSession("s-a", 11, originA, "Repo A", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Since: timestamppb.New(now.Add(-10 * time.Minute))}),
			reviewSession("s-b", 12, originB, "Repo B", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Since: timestamppb.New(now.Add(-5 * time.Minute))}),
		}
		cmd, out := prTestCmd(true)
		if err := prSignOffs(context.Background(), cmd, &prFake{sessions: sessions}, prSignOffsOptions{repo: "OTHER/APP", asJSON: true, now: fixedNow}); err != nil {
			t.Fatalf("prSignOffs: %v", err)
		}
		var env prSignOffsJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.SignOffs) != 1 || env.SignOffs[0].SessionID != "s-b" || env.SignOffs[0].Repo != "other/app" ||
			env.SignOffs[0].ApproveCommand != "boss pr approve 12 --repo other/app" {
			t.Fatalf("got = %+v, want only s-b with --repo other/app", env.SignOffs)
		}
	})

	t.Run("approve command disambiguates shared PR numbers across repos and falls back without repo", func(t *testing.T) {
		sessions := []*pb.Session{
			reviewSession("s-a", 7, originA, "Acme PR 7", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Since: timestamppb.New(now.Add(-20 * time.Minute)),
			}),
			reviewSession("s-b", 7, originB, "Other PR 7", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Since: timestamppb.New(now.Add(-10 * time.Minute)),
			}),
			reviewSession("s-no-repo", 9, "", "No repo URL", &pb.SessionAttention{
				Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Since: timestamppb.New(now.Add(-5 * time.Minute)),
			}),
		}

		cmd, out := prTestCmd(true)
		if err := prSignOffs(context.Background(), cmd, &prFake{sessions: sessions}, prSignOffsOptions{asJSON: true, now: fixedNow}); err != nil {
			t.Fatalf("prSignOffs: %v", err)
		}
		var env prSignOffsJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.SignOffs) != 3 {
			t.Fatalf("len(sign_offs) = %d, want 3", len(env.SignOffs))
		}
		if got := env.SignOffs[0].ApproveCommand; got != "boss pr approve 7 --repo acme/app" {
			t.Fatalf("first approve_command = %q, want boss pr approve 7 --repo acme/app", got)
		}
		if got := env.SignOffs[1].ApproveCommand; got != "boss pr approve 7 --repo other/app" {
			t.Fatalf("second approve_command = %q, want boss pr approve 7 --repo other/app", got)
		}
		if got := env.SignOffs[2].ApproveCommand; got != "boss pr approve 9" {
			t.Fatalf("third approve_command = %q, want boss pr approve 9", got)
		}

		// Executing the emitted command against boss pr approve resolves s-b unambiguously.
		f := &prFake{
			sessions: sessions,
			approve:  &pb.VerifyApproveResult{IsApproved: true, HeadSha: "abcdef01", Waives: "human-review:ui"},
		}
		g := New(func(*cobra.Command) (Client, error) { return &prCallerFake{prFake: f}, nil }, Options{})
		root := &cobra.Command{Use: "boss"}
		root.AddCommand(g.PRCmd())
		var approveOut strings.Builder
		root.SetOut(&approveOut)
		root.SetErr(&approveOut)
		root.SetArgs(strings.Fields(env.SignOffs[1].ApproveCommand)[1:])
		if err := root.Execute(); err != nil {
			t.Fatalf("execute emitted approve command %q: %v", env.SignOffs[1].ApproveCommand, err)
		}
		if len(f.verbs) != 1 || f.verbs[0].sessionID != "s-b" {
			t.Fatalf("approve verbs = %+v, want single approve on s-b", f.verbs)
		}
	})

	t.Run("approve command shell-quotes unsafe repo slugs and drops control chars", func(t *testing.T) {
		cases := []struct {
			name   string
			origin string
			want   string
		}{
			{
				name:   "plain slug stays unquoted",
				origin: "git@github.com:My-Org/my_repo.v2.git",
				want:   "boss pr approve 7 --repo my-org/my_repo.v2",
			},
			{
				name:   "query command substitution is single-quoted",
				origin: "git@github.com:acme/app?$(id)",
				want:   "boss pr approve 7 --repo 'acme/app?$(id)'",
			},
			{
				name:   "fragment semicolon is single-quoted",
				origin: "git@github.com:acme/app#;id",
				want:   "boss pr approve 7 --repo 'acme/app#;id'",
			},
			{
				name:   "embedded single quote is POSIX-escaped",
				origin: "git@github.com:acme/app'$(id)",
				want:   `boss pr approve 7 --repo 'acme/app'\''$(id)'`,
			},
			{
				name:   "spaces and pipes are single-quoted",
				origin: "git@github.com:acme/app | sh",
				want:   "boss pr approve 7 --repo 'acme/app | sh'",
			},
			{
				name:   "backticks are single-quoted",
				origin: "git@github.com:acme/app`id`",
				want:   "boss pr approve 7 --repo 'acme/app`id`'",
			},
			{
				name:   "newline drops --repo to prevent multiline injection",
				origin: "git@github.com:acme/app\n;id",
				want:   "boss pr approve 7",
			},
			{
				name:   "escape sequence drops --repo to prevent terminal injection",
				origin: "git@github.com:acme/app\x1b[31m",
				want:   "boss pr approve 7",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := reviewSession("s-1", 7, tc.origin, "Review me", &pb.SessionAttention{
					Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
					Since: timestamppb.New(now.Add(-5 * time.Minute)),
				})
				jcmd, jout := prTestCmd(true)
				if err := prSignOffs(context.Background(), jcmd, &prFake{sessions: []*pb.Session{s}}, prSignOffsOptions{asJSON: true, now: fixedNow}); err != nil {
					t.Fatalf("prSignOffs json: %v", err)
				}
				var env prSignOffsJSON
				if err := json.Unmarshal(jout.Bytes(), &env); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if len(env.SignOffs) != 1 || env.SignOffs[0].ApproveCommand != tc.want {
					t.Fatalf("json approve_command = %q, want %q", env.SignOffs[0].ApproveCommand, tc.want)
				}

				hcmd, hout := prTestCmd(false)
				if err := prSignOffs(context.Background(), hcmd, &prFake{sessions: []*pb.Session{s}}, prSignOffsOptions{now: fixedNow}); err != nil {
					t.Fatalf("prSignOffs human: %v", err)
				}
				if !strings.Contains(hout.String(), tc.want) {
					t.Fatalf("human output missing %q:\n%s", tc.want, hout.String())
				}
			})
		}

		if got := prverdict.ShellQuoteRepo(""); got != "''" {
			t.Fatalf("prverdict.ShellQuoteRepo(\"\") = %q, want ''", got)
		}
	})

	t.Run("empty list prints human message and empty json array with exit 0", func(t *testing.T) {
		sessions := []*pb.Session{
			reviewSession("s-fix", 1, originA, "Not a sign-off", &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_FIX}),
		}
		cmd, out := prTestCmd(false)
		if err := prSignOffs(context.Background(), cmd, &prFake{sessions: sessions}, prSignOffsOptions{now: fixedNow}); err != nil {
			t.Fatalf("human empty: %v", err)
		}
		if got, want := out.String(), "No PRs wait for your sign-off.\n"; got != want {
			t.Fatalf("human empty output = %q, want %q", got, want)
		}

		jcmd, jout := prTestCmd(true)
		if err := prSignOffs(context.Background(), jcmd, &prFake{sessions: sessions}, prSignOffsOptions{asJSON: true, now: fixedNow}); err != nil {
			t.Fatalf("json empty: %v", err)
		}
		if !strings.Contains(jout.String(), `"sign_offs": []`) {
			t.Fatalf("json empty output = %q, want non-null empty array", jout.String())
		}
	})

	t.Run("list sessions error surfaces in human and json modes", func(t *testing.T) {
		f := &prFake{listErr: errors.New("daemon down")}
		cmd, _ := prTestCmd(false)
		err := prSignOffs(context.Background(), cmd, f, prSignOffsOptions{now: fixedNow})
		if err == nil || !strings.Contains(err.Error(), "daemon down") {
			t.Fatalf("human err = %v, want daemon down", err)
		}

		jcmd, jout := prTestCmd(true)
		err = prSignOffs(context.Background(), jcmd, f, prSignOffsOptions{asJSON: true, now: fixedNow})
		if err == nil {
			t.Fatal("json mode returned nil error")
		}
		var body struct {
			OK    bool `json:"ok"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if e := json.Unmarshal(jout.Bytes(), &body); e != nil || body.OK || !strings.Contains(body.Error.Message, "daemon down") {
			t.Fatalf("json error envelope = %s (%v)", jout.String(), e)
		}
	})

	t.Run("lister still skips archived rows defensively", func(t *testing.T) {
		archived := reviewSession("s-arch", 99, originA, "Archived", &pb.SessionAttention{
			Kind:  pb.AttentionKind_ATTENTION_KIND_REVIEW,
			Since: timestamppb.New(now.Add(-time.Hour)),
		})
		archived.ArchivedAt = timestamppb.New(now)
		lister := rawSessionLister{sessions: []*pb.Session{archived}}
		cmd, out := prTestCmd(false)
		if err := prSignOffs(context.Background(), cmd, lister, prSignOffsOptions{now: fixedNow}); err != nil {
			t.Fatalf("prSignOffs: %v", err)
		}
		if got, want := out.String(), "No PRs wait for your sign-off.\n"; got != want {
			t.Fatalf("output = %q, want %q", got, want)
		}
	})
}

type rawSessionLister struct {
	sessions []*pb.Session
}

func (r rawSessionLister) ListSessions(_ context.Context, _ *pb.ListSessionsRequest, _ rpc.SessionReadOptions) ([]*pb.Session, error) {
	return r.sessions, nil
}

func TestFormatWaitDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-30 * time.Second, "<1m"},
		{0, "<1m"},
		{59 * time.Second, "<1m"},
		{time.Minute, "1m"},
		{12*time.Minute + 45*time.Second, "12m"},
		{time.Hour, "1h"},
		{75 * time.Minute, "1h 15m"},
		{24 * time.Hour, "1d"},
		{51*time.Hour + 10*time.Minute, "2d 3h"},
	}
	for _, tc := range cases {
		if got := formatWaitDuration(tc.d); got != tc.want {
			t.Errorf("formatWaitDuration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestPRSignOffsCmdRegistered(t *testing.T) {
	now := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	f := &prFake{sessions: []*pb.Session{
		reviewSession("s-1", 4479, originA, "Ship it", &pb.SessionAttention{
			Kind:      pb.AttentionKind_ATTENTION_KIND_REVIEW,
			ParkLabel: "high: UI",
			Since:     timestamppb.New(now.Add(-15 * time.Minute)),
		}),
	}}
	g := New(func(*cobra.Command) (Client, error) { return &prCallerFake{prFake: f}, nil }, Options{})
	root := &cobra.Command{Use: "boss"}
	root.AddCommand(g.PRCmd())

	c, _, err := root.Find([]string{"pr", "sign-offs"})
	if err != nil || c.Name() != "sign-offs" {
		t.Fatalf("boss pr sign-offs not registered: %v", err)
	}
	for _, flag := range []string{"repo", cliutil.JSONFlagName} {
		if c.Flags().Lookup(flag) == nil {
			t.Fatalf("boss pr sign-offs lacks --%s", flag)
		}
	}

	var out strings.Builder
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"pr", "sign-offs", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute boss pr sign-offs --json: %v", err)
	}
	var env prSignOffsJSON
	if err := json.Unmarshal([]byte(out.String()), &env); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out.String())
	}
	if len(env.SignOffs) != 1 || env.SignOffs[0].PR != 4479 {
		t.Fatalf("got = %+v, want PR 4479", env.SignOffs)
	}

	root.SetArgs([]string{"pr", "sign-offs", "extra-arg"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected error for unexpected positional argument")
	}
}
