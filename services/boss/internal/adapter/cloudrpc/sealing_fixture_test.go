package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
)

var cannotSealText = daemoncaps.DeviceVerificationRequiredText("this machine")

func assertCannotSeal(t *testing.T, err, cause error) {
	t.Helper()
	var source *connect.Error
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.As(err, &source) || source.Message() != cannotSealText {
		t.Fatalf("err = %v, want FailedPrecondition %q", err, cannotSealText)
	}
	if cause != nil && !errors.Is(err, cause) {
		t.Fatalf("err = %v, want cause %v", err, cause)
	}
}

const readySealingOrg = "org-ready"

var readySealingKey = bytes.Repeat([]byte{0x5a}, contentkey.KeySize)

type anyOrgSealingKeys struct{ key []byte }

func (k anyOrgSealingKeys) Get(contentkey.KeyRef) ([]byte, bool) {
	return bytes.Clone(k.key), true
}

func (k anyOrgSealingKeys) SealingKey(_ context.Context, organizationID string) (sealingKeyResult, error) {
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: organizationID, Version: 1}
	return sealingKeyResult{status: sealingKeyReady, key: bytes.Clone(k.key), ref: ref}, nil
}

func (k anyOrgSealingKeys) UserSealingKey(context.Context) (sealingKeyResult, error) {
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}
	return sealingKeyResult{status: sealingKeyReady, key: bytes.Clone(k.key), ref: ref}, nil
}

type readySealing struct {
	org   string
	key   []byte
	chats []string
	repos []string
	crons []string
}

func (r readySealing) install(c *RemoteClient) {
	org, key := r.org, r.key
	if org == "" {
		org = readySealingOrg
	}
	if len(key) == 0 {
		key = readySealingKey
	}
	c.useSealedKeys(anyOrgSealingKeys{key: key})
	for _, chat := range r.chats {
		c.sealed.cacheChatOrg(chat, org)
	}
	for _, repo := range r.repos {
		c.sealed.recordAggregatedRepoOrg(&pb.AggregatedRepo{OrganizationId: org, Daemons: []*pb.DaemonRepoRef{{RepoId: repo}}})
	}
	for _, cron := range r.crons {
		c.sealed.recordCronJobOrg(&pb.CronJobWithDaemon{OrganizationId: org, Job: &pb.CronJob{Id: cron}})
	}
}

func openedSealed[T any, M envelope.Message[T]](msg M) M {
	fields := sealedOpenIdentities[msg.ProtoReflect().Descriptor().FullName()]
	opened, err := envelope.Open(msg, fields, testKeyOpener{key: readySealingKey})
	if err != nil {
		return msg
	}
	return M(opened)
}
