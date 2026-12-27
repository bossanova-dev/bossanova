package upstream

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/config"
)

type fixedIdentity struct {
	id  config.RepoIdentity
	err error
}

func (f fixedIdentity) Identity(context.Context, string) (config.RepoIdentity, error) {
	return f.id, f.err
}

func TestDecidedRepoMode_SaysWhenARefusalIsOnlyAFailedCheck_Chat_AC534610(t *testing.T) {
	checkout := t.TempDir()
	verified := config.RepoIdentity{Host: "github.com", ProviderRepoID: 7, IsIDVerified: true, LocalPath: checkout, Name: "acme/widgets"}
	// What an identity is while the network is down.
	unverified := config.RepoIdentity{Host: "github.com", LocalPath: checkout, Name: "acme/widgets"}
	local := config.RepoIdentity{LocalPath: checkout}
	granted := []config.CloudControlRepoGrant{{Host: "github.com", RepoID: 7, Name: "acme/widgets", Checkout: checkout, Mode: "full"}}
	elsewhere := []config.CloudControlRepoGrant{{Host: "github.com", RepoID: 9, Name: "acme/other", Checkout: t.TempDir(), Mode: "full"}}
	for name, tc := range map[string]struct {
		machine  string
		grants   []config.CloudControlRepoGrant
		identity fixedIdentity
		wantFull bool
		wantErr  bool
	}{
		"a full machine":                              {machine: "full", identity: fixedIdentity{id: unverified}, wantFull: true},
		"a full machine needs no identity":            {machine: "full", identity: fixedIdentity{err: errors.New("no database")}, wantFull: true},
		"a read-only machine":                         {machine: "read-only", identity: fixedIdentity{id: unverified}},
		"a granted repository":                        {machine: "read-only", grants: granted, identity: fixedIdentity{id: verified}, wantFull: true},
		"a granted repository, network down":          {machine: "read-only", grants: granted, identity: fixedIdentity{id: unverified}, wantErr: true},
		"a granted repository, database down":         {machine: "read-only", grants: granted, identity: fixedIdentity{err: errors.New("no database")}, wantErr: true},
		"another repository is granted, network down": {machine: "read-only", grants: elsewhere, identity: fixedIdentity{id: unverified}},
		"a repository with no remote":                 {machine: "read-only", grants: granted, identity: fixedIdentity{id: local}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			t.Setenv("BOSS_SETTINGS_PATH", path)
			if err := config.SaveTo(path, config.Settings{CloudControl: tc.machine, CloudControlRepos: tc.grants}); err != nil {
				t.Fatal(err)
			}
			policy := NewCloudControlPolicy(zerolog.Nop())
			policy.RepoIdentities = tc.identity
			mode, err := policy.DecidedRepoMode(t.Context(), "repo-1")
			if (err != nil) != tc.wantErr || (mode == config.CloudControlFull) != tc.wantFull {
				t.Fatalf("mode = %v, %v; want full: %v, undecided: %v", mode, err, tc.wantFull, tc.wantErr)
			}
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			if mode, err := policy.DecidedRepoMode(t.Context(), "repo-1"); err == nil || mode == config.CloudControlFull {
				t.Fatalf("with unreadable settings mode = %v, %v; want undecided", mode, err)
			}
		})
	}
}
