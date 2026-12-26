package envelope_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

type sessionFixtureSealer struct{ key, salt []byte }

func (s sessionFixtureSealer) Seal(ref *pb.ContentKeyRef, aad, body []byte) (*pb.SealedBody, error) {
	derived, err := hkdf.Key(sha256.New, s.key, s.salt, "bossanova content body v1\x00", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	keyRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.ScopeKind), ScopeID: ref.ScopeId, Version: ref.KeyVersion}
	encoded, err := keyRef.Encode()
	if err != nil {
		return nil, err
	}
	bound := []byte("bossanova content body v1\x00")
	for _, v := range [][]byte{encoded, aad} {
		bound = binary.BigEndian.AppendUint32(bound, uint32(len(v)))
		bound = append(bound, v...)
	}
	return &pb.SealedBody{KeyRef: ref, Salt: s.salt, Ciphertext: aead.Seal(nil, make([]byte, 12), body, bound)}, nil
}

type sessionFixtureOpener struct{ key []byte }

func (o sessionFixtureOpener) Open(sealed *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := sealed.GetKeyRef()
	return contentkey.Open(o.key, contentkey.Sealed{
		Ref: contentkey.KeyRef{
			ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
			ScopeID:   ref.GetScopeId(),
			Version:   ref.GetKeyVersion(),
		},
		Salt:       sealed.GetSalt(),
		Ciphertext: sealed.GetCiphertext(),
	}, aad)
}

func TestSealedSessionFixture(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	session := &pb.Session{Id: "sealed-fixture", OrganizationId: "org-fixture", RepoId: "repo-fixture", OwnerUserId: "user-fixture", Title: "A sealed session", Plan: "The private implementation plan"}
	sealed, err := envelope.Seal(session, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1}, []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}, sessionFixtureSealer{key: key, salt: bytes.Repeat([]byte{9}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := proto.Marshal(sealed)
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		Key, Session []byte
		Title, Plan  string
	}{key, wire, session.Title, session.Plan}
	encoded, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	const path = "testdata/sealed-session.json"
	if os.Getenv("UPDATE_SEALED_FIXTURE") == "1" {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, encoded) {
		t.Fatal("sealed session fixture is stale; run UPDATE_SEALED_FIXTURE=1 go test ./kit/envelope -run TestSealedSessionFixture")
	}
	aad, err := envelope.HeaderAAD(sealed, []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = contentkey.Open(key, contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-fixture", Version: 1}, Salt: sealed.SealedBody.Salt, Ciphertext: sealed.SealedBody.Ciphertext}, aad)
	if err != nil {
		t.Fatal(err)
	}
}

func TestSealedTranscriptFixture(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	transcript := &pb.GetChatTranscriptResponse{
		Exists:             true,
		FinalAssistantText: "The private final reply",
		Messages: []*pb.ChatMessage{
			{Role: "user", Text: "The private question"},
			{Role: "assistant", Text: "The private answer"},
		},
	}
	sealed, err := envelope.Seal(
		transcript,
		&pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1},
		nil,
		sessionFixtureSealer{key: key, salt: bytes.Repeat([]byte{9}, 32)},
	)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &pb.ProxyGetChatTranscriptResponse{
		Messages:           sealed.GetMessages(),
		FinalAssistantText: sealed.GetFinalAssistantText(),
		Exists:             sealed.GetExists(),
		Reason:             sealed.GetReason(),
		SealedBody:         sealed.GetSealedBody(),
	}
	wire, err := proto.Marshal(proxy)
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		Key, Transcript    []byte
		FinalAssistantText string
		Messages           []string
	}{
		Key:                key,
		Transcript:         wire,
		FinalAssistantText: transcript.FinalAssistantText,
		Messages:           []string{transcript.Messages[0].Text, transcript.Messages[1].Text},
	}
	encoded, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	const path = "testdata/sealed-transcript.json"
	if os.Getenv("UPDATE_SEALED_FIXTURE") == "1" {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, encoded) {
		t.Fatal("sealed transcript fixture is stale; run UPDATE_SEALED_FIXTURE=1 go test ./kit/envelope -run TestSealedTranscriptFixture")
	}
	proxyClone := proto.CloneOf(proxy)
	if err := envelope.OpenAs(proxyClone, (&pb.GetChatTranscriptResponse{}).ProtoReflect().Type(), nil, sessionFixtureOpener{key: key}); err != nil {
		t.Fatal(err)
	}
	if !proxyClone.GetExists() || proxyClone.GetSealedBody() != nil {
		t.Fatalf("opened header = exists:%v sealed_body:%v", proxyClone.GetExists(), proxyClone.GetSealedBody())
	}
	if proxyClone.GetFinalAssistantText() != transcript.FinalAssistantText {
		t.Fatalf("final_assistant_text = %q, want %q", proxyClone.GetFinalAssistantText(), transcript.FinalAssistantText)
	}
	if len(proxyClone.GetMessages()) != len(transcript.Messages) {
		t.Fatalf("messages len = %d, want %d", len(proxyClone.GetMessages()), len(transcript.Messages))
	}
	for i, want := range transcript.Messages {
		got := proxyClone.GetMessages()[i]
		if got.GetRole() != want.GetRole() || got.GetText() != want.GetText() {
			t.Fatalf("message[%d] = {%q, %q}, want {%q, %q}", i, got.GetRole(), got.GetText(), want.GetRole(), want.GetText())
		}
	}
}

func TestSealedCronJobFixture(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	fields := []string{"id", "repo_id"}
	job := &pb.CronJob{Id: "cron-fixture", RepoId: "repo-fixture", Name: "Nightly sweep", Prompt: "The private cron prompt", GateCommand: "make private-gate"}
	sealed, err := envelope.Seal(job, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1}, fields, sessionFixtureSealer{key: key, salt: bytes.Repeat([]byte{9}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if sealed.GetPrompt() != "" || sealed.GetGateCommand() != "" || sealed.GetName() != job.Name {
		t.Fatalf("sealed cron job = %v, want body fields cleared and header kept", sealed)
	}
	wire, err := proto.Marshal(&pb.ProxyGetCronJobResponse{CronJob: sealed})
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		Key, Response       []byte
		Prompt, GateCommand string
	}{key, wire, job.Prompt, job.GateCommand}
	encoded, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	const path = "testdata/sealed-cron-job.json"
	if os.Getenv("UPDATE_SEALED_FIXTURE") == "1" {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, encoded) {
		t.Fatal("sealed cron job fixture is stale; run UPDATE_SEALED_FIXTURE=1 go test ./kit/envelope -run TestSealedCronJobFixture")
	}
	var response pb.ProxyGetCronJobResponse
	if err := proto.Unmarshal(wire, &response); err != nil {
		t.Fatal(err)
	}
	opened, err := envelope.Open(response.GetCronJob(), fields, sessionFixtureOpener{key: key})
	if err != nil {
		t.Fatal(err)
	}
	if opened.GetPrompt() != job.Prompt || opened.GetGateCommand() != job.GateCommand || opened.GetSealedBody() != nil {
		t.Fatalf("opened cron job = %v", opened)
	}
}

func TestSealedTrackerIssueFixture(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	fields := []string{"external_id"}
	issue := &pb.TrackerIssue{
		ExternalId:     "ENG-42",
		Title:          "Seal tracker issue descriptions",
		Description:    "The private tracker issue description",
		BranchName:     "eng-42-seal-tracker-issues",
		Url:            "https://tracker.example/ENG-42",
		State:          "In Progress",
		ExistingBranch: "eng-42-existing-branch",
	}
	sealed, err := envelope.Seal(issue, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1}, fields, sessionFixtureSealer{key: key, salt: bytes.Repeat([]byte{9}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	want := &pb.TrackerIssue{ExternalId: issue.ExternalId, SealedBody: sealed.GetSealedBody()}
	if sealed.GetSealedBody() == nil || !proto.Equal(sealed, want) {
		t.Fatalf("sealed tracker issue = %v, want only external_id on the header", sealed)
	}
	wire, err := proto.Marshal(&pb.ProxyListTrackerIssuesResponse{Issues: []*pb.TrackerIssue{sealed}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		Key, Response                                              []byte
		Title, Description, BranchName, URL, State, ExistingBranch string
	}{key, wire, issue.Title, issue.Description, issue.BranchName, issue.Url, issue.State, issue.ExistingBranch}
	encoded, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	const path = "testdata/sealed-tracker-issue.json"
	if os.Getenv("UPDATE_SEALED_FIXTURE") == "1" {
		if err := os.MkdirAll("testdata", 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, encoded) {
		t.Fatal("sealed tracker issue fixture is stale; run UPDATE_SEALED_FIXTURE=1 go test ./kit/envelope -run TestSealedTrackerIssueFixture")
	}
	aad, err := envelope.HeaderAAD(sealed, fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := contentkey.Open(key, contentkey.Sealed{
		Ref:        contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-fixture", Version: 1},
		Salt:       sealed.GetSealedBody().GetSalt(),
		Ciphertext: sealed.GetSealedBody().GetCiphertext(),
	}, aad); err != nil {
		t.Fatal(err)
	}
	var response pb.ProxyListTrackerIssuesResponse
	if err := proto.Unmarshal(wire, &response); err != nil {
		t.Fatal(err)
	}
	opened, err := envelope.Open(response.GetIssues()[0], fields, sessionFixtureOpener{key: key})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(opened, issue) {
		t.Fatalf("opened tracker issue = %v, want %v", opened, issue)
	}
}

func TestSealedRepoSettingsFixture(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	fields := []string{"id"}
	repo := &pb.Repo{Id: "repo-fixture", SetupScript: proto.String("make private-setup"), ServeScript: proto.String("make private-serve")}
	sealed, err := envelope.Seal(repo, &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-fixture", KeyVersion: 1}, fields, sessionFixtureSealer{key: key, salt: bytes.Repeat([]byte{9}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	settings := &pb.RepoSettings{Id: repo.GetId(), DisplayName: "fixture", SealedBody: sealed.GetSealedBody()}
	wire, err := proto.Marshal(&pb.ProxyGetRepoResponse{Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	fixture := struct {
		Key, Response            []byte
		SetupScript, ServeScript string
	}{key, wire, repo.GetSetupScript(), repo.GetServeScript()}
	encoded, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	encoded = append(encoded, '\n')
	const path = "testdata/sealed-repo-settings.json"
	if os.Getenv("UPDATE_SEALED_FIXTURE") == "1" {
		if err := os.WriteFile(path, encoded, 0644); err != nil {
			t.Fatal(err)
		}
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, encoded) {
		t.Fatal("sealed repo settings fixture is stale; run UPDATE_SEALED_FIXTURE=1 go test ./kit/envelope -run TestSealedRepoSettingsFixture")
	}
	var response pb.ProxyGetRepoResponse
	if err := proto.Unmarshal(wire, &response); err != nil {
		t.Fatal(err)
	}
	opened := response.GetSettings()
	if err := envelope.OpenAs(opened, (&pb.Repo{}).ProtoReflect().Type(), fields, sessionFixtureOpener{key: key}); err != nil {
		t.Fatal(err)
	}
	if opened.GetSetupScript() != repo.GetSetupScript() || opened.GetServeScript() != repo.GetServeScript() || opened.GetSealedBody() != nil {
		t.Fatalf("opened repo settings = %v", opened)
	}
}
