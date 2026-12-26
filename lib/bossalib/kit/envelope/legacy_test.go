package envelope_test

import (
	"encoding/json"
	"os"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

// The legacy fixtures were sealed by the code before BOS-3084, when a tracker
// issue's title, branch names, link and state were header fields. They are not
// regenerated: they stand for what an older sender still puts on the wire.
type legacyFixture struct {
	Key, Wire                                                  []byte
	Title, Description, BranchName, URL, State, ExistingBranch string
}

func readLegacyFixture(t *testing.T, path string, message proto.Message) legacyFixture {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture legacyFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(fixture.Wire, message); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f legacyFixture) assertIssue(t *testing.T, got *pb.TrackerIssue) {
	t.Helper()
	if got.GetTitle() != f.Title || got.GetBranchName() != f.BranchName || got.GetUrl() != f.URL ||
		got.GetState() != f.State || got.GetExistingBranch() != f.ExistingBranch || got.GetDescription() != f.Description {
		t.Fatalf("opened issue = %v, want %+v", got, f)
	}
}

func TestOpenKeepsAnOlderDaemonsHeaderFields_TerminalEncryption_AC308405(t *testing.T) {
	var listed pb.ProxyListTrackerIssuesResponse
	fixture := readLegacyFixture(t, "testdata/legacy-tracker-issue.json", &listed)
	opened, err := envelope.Open(listed.GetIssues()[0], []string{"external_id"}, sessionFixtureOpener{key: fixture.Key})
	if err != nil {
		t.Fatal(err)
	}
	fixture.assertIssue(t, opened)
}

func TestOpenAsKeepsAnOlderClientsNestedIssue_TerminalEncryption_AC308406(t *testing.T) {
	var request pb.ProxyCreateSessionRequest
	fixture := readLegacyFixture(t, "testdata/legacy-create-session.json", &request)
	arm := &pb.CreateSessionCommand{RepoId: "a", TrackerIssue: request.GetTrackerIssue(), SealedBody: request.GetSealedBody()}
	if err := envelope.OpenAs(arm, request.ProtoReflect().Type(), []string{"repo_id"}, sessionFixtureOpener{key: fixture.Key}); err != nil {
		t.Fatal(err)
	}
	fixture.assertIssue(t, arm.GetTrackerIssue())
}

func TestOpenTakesTheSealedTitleOverAForgedHeader_TerminalEncryption_AC308405(t *testing.T) {
	key := make([]byte, 32)
	issue := &pb.TrackerIssue{ExternalId: "ENG-1", Title: "sealed title"}
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org", KeyVersion: 1}
	sealed, err := envelope.Seal(issue, ref, []string{"external_id"}, sessionFixtureSealer{key: key, salt: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	sealed.Title, sealed.Url = "forged title", "https://forged.example"
	opened, err := envelope.Open(sealed, []string{"external_id"}, sessionFixtureOpener{key: key})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(opened, issue) {
		t.Fatalf("opened issue = %v, want %v", opened, issue)
	}
}
