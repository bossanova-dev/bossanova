package db

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/recurser/bossd/internal/adapter/reposecrets"
	"github.com/recurser/bossd/internal/adapter/reposecrets/reposecretstest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const (
	issuesKeyName = "ISSUES_LINEAR_API_KEY"
	growsKeyName  = "GROWS_LINEAR_API_KEY"
)

func updateTrackerKeys(t *testing.T, store *SQLiteRepoStore, id string, keys map[string]string) *domain.Repo {
	t.Helper()
	repo, err := store.Update(context.Background(), id, UpdateRepoParams{TrackerKeys: keys})
	if err != nil {
		t.Fatalf("update tracker keys: %v", err)
	}
	return repo
}

func wantTrackerKeys(t *testing.T, label string, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("%s: tracker keys = %v, want %v", label, got, want)
	}
}

func TestRepoStore_TrackerKeysLiveInKeyring_Repos_AC309204(t *testing.T) {
	ctx := context.Background()
	ring := reposecretstest.NewRing()
	store := NewRepoStore(setupTestDB(t), WithRepoSecrets(reposecretstest.NewStore(ring)))
	repo := createTestRepo(t, store)
	linear, sentry := markerKeys("named")
	setRepoKeys(t, store, repo.ID, linear, sentry)

	stored := map[string]string{issuesKeyName: "fake-issues", growsKeyName: "fake-grows"}
	wantTrackerKeys(t, "update result", updateTrackerKeys(t, store, repo.ID, stored).TrackerKeys, stored)

	first, err := store.Get(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	first.TrackerKeys[issuesKeyName] = "changed by a caller"
	for label, s := range map[string]*SQLiteRepoStore{"warm": store, "cold": NewRepoStore(store.db, WithRepoSecrets(reposecretstest.NewStore(ring)))} {
		got, err := s.Get(ctx, repo.ID)
		if err != nil {
			t.Fatal(err)
		}
		wantTrackerKeys(t, label, got.TrackerKeys, stored)
	}

	newSentry, name := "sen-marker-next", "renamed"
	for _, params := range []UpdateRepoParams{{SentryAPIKey: &newSentry}, {DisplayName: &name}} {
		got, err := store.Update(ctx, repo.ID, params)
		if err != nil {
			t.Fatal(err)
		}
		wantTrackerKeys(t, "unrelated update", got.TrackerKeys, stored)
	}
	got := updateTrackerKeys(t, store, repo.ID, map[string]string{issuesKeyName: "", growsKeyName: "fake-grows-2"})
	wantTrackerKeys(t, "clear one", got.TrackerKeys, map[string]string{growsKeyName: "fake-grows-2"})
	if got.LinearAPIKey != linear || got.SentryAPIKey != newSentry {
		t.Fatal("a tracker key update lost another key")
	}

	empty := ""
	if _, err := store.Update(ctx, repo.ID, UpdateRepoParams{LinearAPIKey: &empty, SentryAPIKey: &empty}); err != nil {
		t.Fatal(err)
	}
	if !ring.Has(reposecrets.ItemKey(repo.ID)) {
		t.Fatal("clearing the other keys removed an item that holds a named key")
	}
	updateTrackerKeys(t, store, repo.ID, map[string]string{growsKeyName: ""})
	if ring.Has(reposecrets.ItemKey(repo.ID)) {
		t.Fatal("keyring item survived clearing its last key")
	}

	updateTrackerKeys(t, store, repo.ID, stored)
	if err := store.Delete(ctx, repo.ID); err != nil {
		t.Fatal(err)
	}
	if ring.Has(reposecrets.ItemKey(repo.ID)) {
		t.Fatal("keyring item survived deleting the repo")
	}
}

func TestRepoStore_FailedUpdateRestoresTrackerKeys(t *testing.T) {
	ctx := context.Background()
	dbConn, ring, _, store, repo := keyringRepo(t)
	stored := map[string]string{issuesKeyName: "fake-issues"}
	updateTrackerKeys(t, store, repo.ID, stored)
	if _, err := dbConn.ExecContext(ctx, `CREATE TRIGGER boom BEFORE UPDATE ON repos
		WHEN NEW.display_name = 'boom' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	name := "boom"
	if _, err := store.Update(ctx, repo.ID, UpdateRepoParams{DisplayName: &name, TrackerKeys: map[string]string{issuesKeyName: "fake-new", growsKeyName: "fake-grows"}}); err == nil {
		t.Fatal("Update succeeded through an aborting trigger")
	}
	wantTrackerKeys(t, "keyring item", ringItem(t, ring, repo.ID).TrackerKeys, stored)
}

func TestRepoStore_TrackerKeyWithoutKeyringWritesNothing(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&logs)
	t.Cleanup(func() { log.Logger = previous })

	ctx := context.Background()
	const value = "fake-refused-value"
	for _, flagged := range []bool{false, true} {
		dbConn := setupTestDB(t)
		store := NewRepoStore(dbConn, WithRepoSecrets(reposecrets.NewUnavailable()))
		repo := createTestRepo(t, store)
		if !flagged {
			linear, sentry := markerKeys("nokr")
			setRepoKeys(t, store, repo.ID, linear, sentry)
		} else if _, err := dbConn.ExecContext(ctx, `UPDATE repos SET has_keyring_secrets = 1 WHERE id = ?`, repo.ID); err != nil {
			t.Fatal(err)
		}
		dump := func() string {
			var row string
			if err := dbConn.QueryRowContext(ctx, `SELECT display_name || '|' || linear_api_key || '|' || sentry_api_key || '|' || has_keyring_secrets || '|' || updated_at FROM repos WHERE id = ?`, repo.ID).Scan(&row); err != nil {
				t.Fatal(err)
			}
			return row
		}
		before := dump()

		name, linear := "renamed", "lin-marker-new"
		_, err := store.Update(ctx, repo.ID, UpdateRepoParams{DisplayName: &name, LinearAPIKey: &linear, TrackerKeys: map[string]string{issuesKeyName: value}})
		if !errors.Is(err, domain.ErrTrackerKeysNeedKeyring) {
			t.Fatalf("flagged=%v: err = %v, want ErrTrackerKeysNeedKeyring", flagged, err)
		}
		if after := dump(); after != before {
			t.Fatalf("flagged=%v: the refused update changed the row", flagged)
		}
		if bytes.Contains([]byte(err.Error()), []byte(value)) || bytes.Contains(logs.Bytes(), []byte(value)) {
			t.Fatal("the refused value reached an error or a log line")
		}
	}
}
