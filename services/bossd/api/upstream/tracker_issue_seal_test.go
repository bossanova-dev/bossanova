package upstream

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

// A tracker issue's title, branches, link and state are body fields: the
// orchestrator relays the list and reads none of them.

func markedIssue() *pb.TrackerIssue {
	return &pb.TrackerIssue{
		ExternalId: "ENG-1", PrNumber: 7,
		Title: "wire-marker-title", Description: "wire-marker-description",
		BranchName: "wire-marker-branch", Url: "https://t/wire-marker-url",
		State: "wire-marker-state", ExistingBranch: "wire-marker-existing",
	}
}

// identityOnly is what is left of an issue with its content taken out.
func identityOnly() *pb.TrackerIssue {
	return &pb.TrackerIssue{ExternalId: "ENG-1", PrNumber: 7}
}

// relayIssueList puts a list result through bossd's egress and returns the
// event's wire bytes and the issue in it, as the orchestrator receives them.
func relayIssueList(t *testing.T, c *StreamClient) ([]byte, *pb.TrackerIssue) {
	t.Helper()
	event := &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
		CommandId: "issues", Ok: true,
		Payload: &pb.CommandResult_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesResponse{
			Issues: []*pb.TrackerIssue{markedIssue()},
		}},
	}}}
	redactor := c.newCloudRedactor()
	redactor.scope = []string{"repo"}
	redactor.redactForCloud(t.Context(), event)
	wire, err := proto.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return wire, event.GetResult().GetListTrackerIssues().GetIssues()[0]
}

func TestRelayedTrackerIssueListHasNoContentInTheClear_TerminalEncryption_AC308401(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	wire, issue := relayIssueList(t, newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), egressKeys{key: key}))

	for _, content := range []string{"wire-marker-title", "wire-marker-description", "wire-marker-branch", "wire-marker-url", "wire-marker-state", "wire-marker-existing"} {
		if bytes.Contains(wire, []byte(content)) {
			t.Errorf("the relayed event carries %s in the clear", content)
		}
	}
	opened, err := envelope.Open(issue, trackerIssueIdentityFields, cloudBodySealer{key: key})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(opened, markedIssue()) {
		t.Fatalf("opened issue = %v, want %v", opened, markedIssue())
	}
}

func TestKeylessDaemonSendsOnlyAnIssuesIdentity_TerminalEncryption_AC308402(t *testing.T) {
	_, issue := relayIssueList(t, newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), egressKeys{closed: true}))
	if !proto.Equal(issue, identityOnly()) {
		t.Fatalf("issue = %v, want its identity alone", issue)
	}
}

func TestPrivateModeSendsNoTrackerIssueContent_TerminalEncryption_AC308403(t *testing.T) {
	t.Run("the egress redaction", func(t *testing.T) {
		key := bytes.Repeat([]byte{7}, 32)
		_, issue := relayIssueList(t, newSwitchTestClient(switchOffPolicy(fixedCloudControl("private")), egressKeys{key: key}))
		if !proto.Equal(issue, identityOnly()) {
			t.Fatalf("issue = %v, want its identity alone and no sealed body", issue)
		}
	})
	t.Run("the list command", func(t *testing.T) {
		c, handler, _ := sealingClient()
		c.cloudControl = switchOffPolicy(fixedCloudControl("private"))
		handler.issues = &pb.ListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{markedIssue()}}
		result := dispatchResult(t, c, &pb.OrchestratorCommand{CommandId: "issues", Cmd: &pb.OrchestratorCommand_ListTrackerIssues{ListTrackerIssues: &pb.ListTrackerIssuesCommand{RepoId: "a"}}})
		if result.GetOk() || len(result.GetListTrackerIssues().GetIssues()) != 0 {
			t.Fatalf("result = %v, want the list refused", result)
		}
	})
}

// With encryption not required and no key, the list is what it was, as a
// session's title and branch are.
func TestKeylessDaemonWithEncryptionOffListsPlainIssues_TerminalEncryption_AC308404(t *testing.T) {
	_, issue := relayIssueList(t, newSwitchTestClient(switchOffPolicy(fixedCloudControl("full")), egressKeys{}))
	if !proto.Equal(issue, markedIssue()) {
		t.Fatalf("issue = %v, want it unchanged", issue)
	}
}
