package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/boss/api/cli/cliutil"
)

// archiveTestSessionID is long enough (>= 32 chars) that cliutil.ResolveSessionID
// passes it through without a ListSessions prefix lookup.
const archiveTestSessionID = "11111111-2222-3333-4444-555555555555"

// runArchiveAgainst drives the real `boss archive` command through the real
// LocalClient against an consumer-owned RPC fake (BOS-1380).
func runArchiveAgainst(t *testing.T, daemon *sessionDaemonFake, env map[string]string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("BOSS_SOCKET", daemon.SocketPath())
	stubEnv(t, env)
	cmd := archiveCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{archiveTestSessionID}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func newArchiveTestDaemon(t *testing.T) *sessionDaemonFake {
	t.Helper()
	d := newSessionDaemonFake(t)
	d.AddSession(&pb.Session{Id: archiveTestSessionID, Title: "Add dark mode"})
	return d
}

func TestRunArchive_ArchivedHumanOutput(t *testing.T) {
	d := newArchiveTestDaemon(t)
	out, err := runArchiveAgainst(t, d, nil)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	want := "Session " + archiveTestSessionID + " archived (Add dark mode).\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

func TestRunArchive_PendingHumanOutput(t *testing.T) {
	d := newArchiveTestDaemon(t)
	d.SetArchiveDeferred("chat-build-1")
	out, err := runArchiveAgainst(t, d, nil)
	if err != nil {
		t.Fatalf("a pending archive must exit 0, got %v", err)
	}
	want := "Session " + archiveTestSessionID + " archive pending (chat chat-build-1 working).\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
}

func TestRunArchive_PendingOnStalledChatSaysForHowLong(t *testing.T) {
	cases := []struct {
		name    string
		seconds int32
		want    string
	}{
		{name: "twelve minutes", seconds: 12*60 + 40, want: "chat chat-build-1 has had no progress for over 12 minutes"},
		{name: "under a minute", seconds: 20, want: "chat chat-build-1 has had no progress for over 1 minute"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newArchiveTestDaemon(t)
			d.SetArchiveDeferredStalled("chat-build-1", tc.seconds)
			out, err := runArchiveAgainst(t, d, nil)
			if err != nil {
				t.Fatalf("a pending archive must exit 0, got %v", err)
			}
			want := "Session " + archiveTestSessionID + " archive pending: " + tc.want + ".\n"
			if out != want {
				t.Fatalf("stdout = %q, want %q", out, want)
			}
		})
	}
}

// A refusal exits non-zero, names what is at risk and what to do about it, and
// --force is not consent. A person gets the command that deletes; an agent is
// told to keep the work first and to use the flag only once the user agrees.
func TestRunArchive_RefusalNamesTheFlag_Sessions_AC309005(t *testing.T) {
	const hold = pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES
	d := newArchiveTestDaemon(t)
	d.archiveRefusal = archiverefusal.NewError(hold, "notes.txt", errors.New("held"))

	_, err := runArchiveAgainst(t, d, nil)
	want := "session " + archiveTestSessionID + " not archived. " +
		"Archiving would permanently delete files that are not in git, including notes.txt. " +
		"Copy or commit anything you want to keep. To delete it and archive, run: boss archive " + archiveTestSessionID + " --discard-files"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}

	if _, err := runArchiveAgainst(t, d, nil, "--force"); err == nil || !strings.HasSuffix(err.Error(), " --force --discard-files") {
		t.Fatalf("error = %v, want the forced command to keep --force", err)
	}

	_, err = runArchiveAgainst(t, d, map[string]string{"BOSS_AGENT_SESSION_ID": "chat-1"})
	wantAgent := "session " + archiveTestSessionID + " not archived. " +
		"Archiving would permanently delete files that are not in git, including notes.txt. " +
		"Commit or copy anything that matters, then run: boss archive " + archiveTestSessionID +
		". Use --discard-files only after the user has agreed to delete what is left."
	if err == nil || err.Error() != wantAgent {
		t.Fatalf("agent error = %v, want %q", err, wantAgent)
	}

	out, err := runArchiveAgainst(t, d, nil, "--json")
	if err == nil {
		t.Fatal("--json refusal exited 0")
	}
	var envelope cliutil.JSONErrorEnvelope
	if decodeErr := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &envelope); decodeErr != nil {
		t.Fatalf("decode %q: %v", out, decodeErr)
	}
	if envelope.Error.ConnectCode != "failed_precondition" || envelope.Error.Message != want {
		t.Fatalf("envelope = %+v", envelope.Error)
	}

	if _, err := runArchiveAgainst(t, d, nil, "--discard-files"); err != nil {
		t.Fatalf("consented archive: %v", err)
	}
}

func TestRunArchive_JSONEnvelope(t *testing.T) {
	decode := func(t *testing.T, out string) map[string]any {
		t.Helper()
		var env map[string]any
		if err := json.Unmarshal([]byte(out), &env); err != nil {
			t.Fatalf("stdout is not JSON: %v\n%s", err, out)
		}
		return env
	}

	t.Run("archived", func(t *testing.T) {
		d := newArchiveTestDaemon(t)
		out, err := runArchiveAgainst(t, d, nil, "--json")
		if err != nil {
			t.Fatalf("archive --json: %v", err)
		}
		env := decode(t, out)
		if env["outcome"] != "archived" {
			t.Errorf("outcome = %v, want archived", env["outcome"])
		}
		// Always emitted, empty when archived.
		if v, ok := env["blocking_chat_id"]; !ok || v != "" {
			t.Errorf("blocking_chat_id = %v (present=%v), want present and empty", v, ok)
		}
		sess, _ := env["session"].(map[string]any)
		if sess["id"] != archiveTestSessionID || sess["title"] != "Add dark mode" {
			t.Errorf("session = %v, want id+title", sess)
		}
	})

	t.Run("pending", func(t *testing.T) {
		d := newArchiveTestDaemon(t)
		d.SetArchiveDeferred("chat-build-1")
		out, err := runArchiveAgainst(t, d, nil, "--json")
		if err != nil {
			t.Fatalf("archive --json: %v", err)
		}
		env := decode(t, out)
		if env["outcome"] != "pending" || env["blocking_chat_id"] != "chat-build-1" {
			t.Errorf("envelope = %v, want pending on chat-build-1", env)
		}
	})
}

func TestRunArchive_ForceAndRequesterReachTheRequest(t *testing.T) {
	d := newArchiveTestDaemon(t)
	d.SetArchiveDeferred("chat-build-1")
	out, err := runArchiveAgainst(t, d, map[string]string{"BOSS_AGENT_SESSION_ID": " chat-self "}, "--force")
	if err != nil {
		t.Fatalf("archive --force: %v", err)
	}
	if !strings.Contains(out, "archived (Add dark mode)") {
		t.Errorf("stdout = %q, want the archived line (force bypasses deferral)", out)
	}
	reqs := d.ArchiveSessionRequests()
	if len(reqs) != 1 {
		t.Fatalf("ArchiveSession requests = %d, want 1", len(reqs))
	}
	if !reqs[0].GetShouldForce() {
		t.Error("should_force not sent for --force")
	}
	if got := reqs[0].GetRequesterAgentSessionId(); got != "chat-self" {
		t.Errorf("requester_agent_session_id = %q, want chat-self from $BOSS_AGENT_SESSION_ID", got)
	}
}

func TestRunArchive_NoRequesterOutsideASession(t *testing.T) {
	d := newArchiveTestDaemon(t)
	if _, err := runArchiveAgainst(t, d, nil); err != nil {
		t.Fatalf("archive: %v", err)
	}
	reqs := d.ArchiveSessionRequests()
	if len(reqs) != 1 || reqs[0].GetRequesterAgentSessionId() != "" || reqs[0].GetShouldForce() {
		t.Fatalf("requests = %v, want one unforced request with no requester", reqs)
	}
}
