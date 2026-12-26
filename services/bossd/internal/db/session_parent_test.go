package db

import (
	"context"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

func createLinkedSession(t *testing.T, store *SQLiteSessionStore, params CreateSessionParams) *models.Session {
	t.Helper()
	params.WorktreePath = "/tmp/wt/" + params.BranchName
	params.BaseBranch = "main"
	sess, err := store.Create(context.Background(), params)
	if err != nil {
		t.Fatalf("create session %s: %v", params.Title, err)
	}
	return sess
}

func getSession(t *testing.T, store *SQLiteSessionStore, id string) *models.Session {
	t.Helper()
	sess, err := store.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	return sess
}

func TestSessionStoreParentTracker(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	store := NewSessionStore(database)
	ctx := context.Background()
	ticket, epicID := "ABC-2", "ABC-1"
	sess := createLinkedSession(t, store, CreateSessionParams{
		RepoID: repo.ID, Title: "child", BranchName: "child", TrackerID: &ticket, EpicTrackerID: &epicID,
	})
	if got := getSession(t, store, sess.ID); got.EpicTrackerID == nil || *got.EpicTrackerID != epicID {
		t.Fatalf("epic tracker id = %v, want %s", got.EpicTrackerID, epicID)
	}

	written, err := store.SetParentTracker(ctx, sess.ID, "ABC-999", "ABC-3")
	if err != nil || written {
		t.Fatalf("answer for a ticket the session no longer has: written=%v err=%v", written, err)
	}
	if written, err = store.SetParentTracker(ctx, sess.ID, ticket, "ABC-3"); err != nil || !written {
		t.Fatalf("set parent tracker: written=%v err=%v", written, err)
	}
	got := getSession(t, store, sess.ID)
	if got.ParentTrackerID == nil || *got.ParentTrackerID != "ABC-3" {
		t.Fatalf("parent tracker id = %v, want ABC-3", got.ParentTrackerID)
	}
	if !got.UpdatedAt.Equal(sess.UpdatedAt) {
		t.Errorf("updated_at moved from %v to %v", sess.UpdatedAt, got.UpdatedAt)
	}

	title := "renamed"
	if _, err := store.Update(ctx, sess.ID, domain.UpdateSessionParams{Title: &title}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	got = getSession(t, store, sess.ID)
	if got.ParentTrackerID == nil || got.EpicTrackerID == nil {
		t.Fatalf("an unrelated update dropped the links: parent=%v epic=%v", got.ParentTrackerID, got.EpicTrackerID)
	}

	next := "ABC-4"
	nextPtr := &next
	if _, err := store.Update(ctx, sess.ID, domain.UpdateSessionParams{TrackerID: &nextPtr}); err != nil {
		t.Fatalf("relink: %v", err)
	}
	got = getSession(t, store, sess.ID)
	if got.ParentTrackerID != nil {
		t.Errorf("parent tracker id = %q after the ticket changed, want cleared", *got.ParentTrackerID)
	}
	if got.EpicTrackerID == nil || *got.EpicTrackerID != epicID {
		t.Errorf("epic tracker id = %v after the ticket changed, want %s", got.EpicTrackerID, epicID)
	}

	adopted := "ABC-7"
	if _, err := store.Update(ctx, sess.ID, domain.UpdateSessionParams{EpicTrackerID: &adopted}); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got = getSession(t, store, sess.ID); got.EpicTrackerID == nil || *got.EpicTrackerID != adopted {
		t.Errorf("epic tracker id = %v, want %s", got.EpicTrackerID, adopted)
	}
}

func TestSessionStoreArchivedAndDeletedParent(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	store := NewSessionStore(database)
	ctx := context.Background()
	ticket := "ABC-1"
	first := createLinkedSession(t, store, CreateSessionParams{RepoID: repo.ID, Title: "first", BranchName: "first", TrackerID: &ticket})
	second := createLinkedSession(t, store, CreateSessionParams{RepoID: repo.ID, Title: "second", BranchName: "second", TrackerID: &ticket})
	child := createLinkedSession(t, store, CreateSessionParams{RepoID: repo.ID, Title: "child", BranchName: "c", ParentSessionID: &first.ID})

	listed := func() []string {
		rows, err := store.ListByTrackerID(ctx, ticket)
		if err != nil {
			t.Fatalf("list by tracker id: %v", err)
		}
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		return ids
	}
	if _, err := database.ExecContext(ctx, `UPDATE sessions SET created_at = '2026-01-01T00:00:00.000Z' WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := listed(), []string{first.ID, second.ID}; !slices.Equal(got, want) {
		t.Fatalf("sessions on the ticket = %v, want oldest first %v", got, want)
	}

	archivedAt := "2026-01-02T00:00:00.000Z"
	archivedPtr := &archivedAt
	if _, err := store.Update(ctx, first.ID, domain.UpdateSessionParams{ArchivedAt: &archivedPtr}); err != nil {
		t.Fatalf("archive parent: %v", err)
	}
	if got, want := listed(), []string{second.ID}; !slices.Equal(got, want) {
		t.Errorf("sessions on the ticket = %v, want %v", got, want)
	}
	if got := getSession(t, store, child.ID); got.ParentSessionID == nil || *got.ParentSessionID != first.ID {
		t.Errorf("archiving the parent changed the link: %v", got.ParentSessionID)
	}

	if err := store.Delete(ctx, first.ID); err != nil {
		t.Fatalf("delete parent: %v", err)
	}
	if got := getSession(t, store, child.ID); got.ParentSessionID != nil {
		t.Errorf("parent session id = %q after the parent was deleted, want cleared", *got.ParentSessionID)
	}
}

func TestSessionStoreListArchivedMerged(t *testing.T) {
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	store := NewSessionStore(database)
	ctx := context.Background()
	parent := createLinkedSession(t, store, CreateSessionParams{RepoID: repo.ID, Title: "parent", BranchName: "parent"})
	epicID, own := "ABC-1", "ABC-2"
	add := func(title string, state machine.State, isArchived bool, params CreateSessionParams) {
		t.Helper()
		params.RepoID, params.Title, params.BranchName = repo.ID, title, title
		sess := createLinkedSession(t, store, params)
		value := int(state)
		update := domain.UpdateSessionParams{State: &value}
		if isArchived {
			at := new("2026-01-02T00:00:00.000Z")
			update.ArchivedAt = &at
		}
		if _, err := store.Update(ctx, sess.ID, update); err != nil {
			t.Fatalf("update %s: %v", title, err)
		}
	}
	add("merged-1", machine.Merged, true, CreateSessionParams{ParentSessionID: &parent.ID})
	add("merged-2", machine.Merged, true, CreateSessionParams{ParentSessionID: &parent.ID})
	add("epic", machine.Merged, true, CreateSessionParams{EpicTrackerID: &epicID, TrackerID: &own})
	add("closed", machine.Closed, true, CreateSessionParams{ParentSessionID: &parent.ID})
	add("listed", machine.Merged, false, CreateSessionParams{ParentSessionID: &parent.ID})
	add("no-parent", machine.Merged, true, CreateSessionParams{})
	add("own-epic", machine.Merged, true, CreateSessionParams{EpicTrackerID: &epicID, TrackerID: &epicID})

	got, err := store.ListArchivedMerged(ctx)
	if err != nil {
		t.Fatalf("list archived merged: %v", err)
	}
	counts := map[string]int{}
	for _, group := range got {
		switch like := group.Like; {
		case like.ParentSessionID != nil && *like.ParentSessionID == parent.ID:
			counts["parent"] += group.Count
		case like.EpicTrackerID != nil && *like.EpicTrackerID == epicID:
			counts["epic"] += group.Count
		default:
			counts["other"] += group.Count
		}
		if group.Like.RepoID != repo.ID {
			t.Errorf("repo id = %q, want %q", group.Like.RepoID, repo.ID)
		}
	}
	if want := (map[string]int{"parent": 2, "epic": 1}); !maps.Equal(counts, want) {
		t.Errorf("counted %v, want %v", counts, want)
	}
}

func TestSessionParentLinkMigrationKeepsExistingSessions(t *testing.T) {
	database, err := OpenInMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	migrations := os.DirFS(migrationsDir())
	const version, previous int64 = 20261225000000, 20261224000000
	if err := dbtest.RunUpTo(database, migrations, previous); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repo := insertPreMigrationRepo(t, database)
	if _, err := database.ExecContext(ctx,
		`INSERT INTO sessions (id, repo_id, title, worktree_path, branch_name, base_branch)
		 VALUES ('existing', ?, 'Existing', '/tmp/wt', 'b', 'main')`, repo.ID); err != nil {
		t.Fatalf("insert pre-migration session: %v", err)
	}

	if err := dbtest.RunUpTo(database, migrations, version); err != nil {
		t.Fatal(err)
	}
	var parent, epicID, ticketParent *string
	if err := database.QueryRowContext(ctx,
		`SELECT parent_session_id, epic_tracker_id, parent_tracker_id FROM sessions WHERE id = 'existing'`,
	).Scan(&parent, &epicID, &ticketParent); err != nil {
		t.Fatal(err)
	}
	if parent != nil || epicID != nil || ticketParent != nil {
		t.Fatalf("existing session got a parent: %v %v %v", parent, epicID, ticketParent)
	}

	if err := dbtest.RunDownTo(database, migrations, previous); err != nil {
		t.Fatal(err)
	}
	columns := tableColumns(t, database, "sessions")
	for _, name := range []string{"parent_session_id", "epic_tracker_id", "parent_tracker_id"} {
		if _, ok := columns[name]; ok {
			t.Errorf("sessions.%s survived the rollback", name)
		}
	}
	var title string
	if err := database.QueryRowContext(ctx, `SELECT title FROM sessions WHERE id = 'existing'`).Scan(&title); err != nil || title != "Existing" {
		t.Fatalf("rollback lost the session: %q %v", title, err)
	}
}
