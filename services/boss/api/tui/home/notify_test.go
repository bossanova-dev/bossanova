package home

import (
	"errors"
	"reflect"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestNotifyCmd(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		paths    map[string]string
		req      NotifyRequest
		wantArgs []string
		wantNil  bool
	}{
		{
			// A terminal-notifier on PATH must NOT be preferred: it may be a
			// stale rbenv/asdf shim that satisfies lookPath but fails at runtime,
			// silently shadowing the always-present osascript path. macOS always
			// uses the zero-dependency osascript notification instead.
			name:  "darwin ignores terminal-notifier and uses osascript",
			goos:  "darwin",
			paths: map[string]string{"terminal-notifier": "/usr/local/bin/terminal-notifier"},
			req:   NotifyRequest{Title: "Bossanova", Body: "review needed", Sound: true},
			wantArgs: []string{
				"osascript", "-e", `display notification "review needed" with title "Bossanova" sound name "default"`,
			},
		},
		{
			name: "darwin falls back to escaped osascript",
			goos: "darwin",
			req:  NotifyRequest{Title: `Bo\\ss "nova"`, Body: `need "input" \\ now`},
			wantArgs: []string{
				"osascript", "-e", `display notification "need \"input\" \\\\ now" with title "Bo\\\\ss \"nova\""`,
			},
		},
		{
			name:  "linux uses notify-send when present",
			goos:  "linux",
			paths: map[string]string{"notify-send": "/usr/bin/notify-send"},
			req:   NotifyRequest{Title: "Bossanova", Body: "review needed", Sound: true},
			wantArgs: []string{
				"/usr/bin/notify-send", "Bossanova", "review needed",
			},
		},
		{
			name:    "linux without notifier is silent",
			goos:    "linux",
			wantNil: true,
		},
		{
			name:    "unsupported platform is silent",
			goos:    "windows",
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookPath := func(name string) (string, error) {
				if path, ok := tt.paths[name]; ok {
					return path, nil
				}
				return "", errors.New("not found")
			}

			cmd, err := notifyCmd(tt.goos, lookPath, tt.req)
			if err != nil {
				t.Fatalf("notifyCmd() error = %v", err)
			}
			if tt.wantNil {
				if cmd != nil {
					t.Fatalf("notifyCmd() = %#v, want nil", cmd)
				}
				return
			}
			if cmd == nil {
				t.Fatal("notifyCmd() = nil, want command")
			}
			if !reflect.DeepEqual(cmd.Args, tt.wantArgs) {
				t.Errorf("command args = %#v, want %#v", cmd.Args, tt.wantArgs)
			}
		})
	}
}

func TestSignOffBatchNotificationBody(t *testing.T) {
	prSession := func(id string, pr int32, sentence string) *pb.Session {
		p := pr
		return &pb.Session{
			Id:       id,
			PrNumber: &p,
			Attention: &pb.SessionAttention{
				Kind:     pb.AttentionKind_ATTENTION_KIND_REVIEW,
				Sentence: sentence,
			},
		}
	}

	tests := []struct {
		name     string
		sessions []*pb.Session
		want     string
	}{
		{
			name:     "empty",
			sessions: nil,
			want:     "",
		},
		{
			name:     "single matches attentionNotificationBody",
			sessions: []*pb.Session{prSession("s1", 4479, "Watch the evidence video")},
			want:     "#4479 needs you · Watch the evidence video",
		},
		{
			name: "two PRs",
			sessions: []*pb.Session{
				prSession("s1", 4479, "Review 1"),
				prSession("s2", 4482, "Review 2"),
			},
			want: "2 PRs wait for your sign-off: #4479, #4482",
		},
		{
			name: "three PRs",
			sessions: []*pb.Session{
				prSession("s1", 4479, "Review 1"),
				prSession("s2", 4482, "Review 2"),
				prSession("s3", 4484, "Review 3"),
			},
			want: "3 PRs wait for your sign-off: #4479, #4482, #4484",
		},
		{
			name: "five PRs lists all five",
			sessions: []*pb.Session{
				prSession("s1", 1, "R1"),
				prSession("s2", 2, "R2"),
				prSession("s3", 3, "R3"),
				prSession("s4", 4, "R4"),
				prSession("s5", 5, "R5"),
			},
			want: "5 PRs wait for your sign-off: #1, #2, #3, #4, #5",
		},
		{
			name: "six PRs caps at five plus one",
			sessions: []*pb.Session{
				prSession("s1", 1, "R1"),
				prSession("s2", 2, "R2"),
				prSession("s3", 3, "R3"),
				prSession("s4", 4, "R4"),
				prSession("s5", 5, "R5"),
				prSession("s6", 6, "R6"),
			},
			want: "6 PRs wait for your sign-off: #1, #2, #3, #4, #5 +1",
		},
		{
			name: "seven PRs caps at five plus two",
			sessions: []*pb.Session{
				prSession("s1", 1, "R1"),
				prSession("s2", 2, "R2"),
				prSession("s3", 3, "R3"),
				prSession("s4", 4, "R4"),
				prSession("s5", 5, "R5"),
				prSession("s6", 6, "R6"),
				prSession("s7", 7, "R7"),
			},
			want: "7 PRs wait for your sign-off: #1, #2, #3, #4, #5 +2",
		},
		{
			name: "sessions without PR numbers fall back to title, branch, or id",
			sessions: []*pb.Session{
				{Id: "s1", Title: "Fix auth", Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW}},
				{Id: "s2", BranchName: "feat/login", Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW}},
				{Id: "s3", Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW}},
			},
			want: "3 PRs wait for your sign-off: Fix auth, feat/login, s3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := signOffBatchNotificationBody(tt.sessions); got != tt.want {
				t.Errorf("signOffBatchNotificationBody() = %q, want %q", got, tt.want)
			}
		})
	}
}
