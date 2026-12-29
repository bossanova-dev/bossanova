package sessionmove

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

func (c *computer) keepCopy() *domain.SessionMove {
	c.t.Helper()
	c.keepCopies(c.t.Context())
	c.Wait()
	for _, other := range c.Peer.Relay.(*cloud).computers {
		other.Wait()
		if moves, err := other.Moves.List(c.t.Context()); err == nil && len(moves) == 1 {
			return &moves[0]
		}
	}
	c.t.Fatal("no copy was kept")
	return nil
}

func TestWorkGoesOnElsewhereDuringSleep_Sessions_AC561501(t *testing.T) {
	_, macbook, buildBox, sess := twoComputers(t)
	macbook.standby = Standby{DaemonID: "build-box", ShouldKeepCopy: true, ShouldComeBack: true}

	copied := macbook.keepCopy()
	if copied.State != domain.SessionReady || buildBox.session(sess.ID) != nil || macbook.Move(t.Context(), sess.ID) != nil {
		t.Fatalf("copy = %+v", copied)
	}
	// What the setup script made there stays when the copy is brought up to date.
	write(t, filepath.Join(buildBox.repo.LocalPath, ".git", "info", "exclude"), "node_modules\n")
	made := filepath.Join(copied.WorktreePath, "node_modules", "made")
	write(t, made, "there")
	git(t, sess.WorktreePath, "rm", "-q", "app.txt")
	git(t, sess.WorktreePath, "commit", "-qm", "more")
	write(t, filepath.Join(sess.WorktreePath, "new.txt"), "changed\n")
	macbook.copies[sess.ID].nextAt = copied.CreatedAt

	if again := macbook.keepCopy(); again.WorktreePath != copied.WorktreePath {
		t.Errorf("the copy was made again in %s", again.WorktreePath)
	}
	if got := buildBox.read(copied.WorktreePath, "new.txt") + buildBox.read(made); got != "changed\nthere" {
		t.Errorf("files = %q", got)
	}
	if _, err := os.Stat(filepath.Join(copied.WorktreePath, "app.txt")); err == nil {
		t.Error("a deleted file is still there")
	}
	if got := git(t, copied.WorktreePath, "status", "--porcelain") + git(t, copied.WorktreePath, "log", "-1", "--format=%s"); got != "?? new.txtmore" {
		t.Errorf("git = %q", got)
	}

	if moved := macbook.Sleep(t.Context()); moved != 1 {
		t.Fatalf("%d sessions moved: %+v", moved, macbook.Move(t.Context(), sess.ID))
	}
	macbook.Wait()
	buildBox.Wait()
	there := buildBox.session(sess.ID)
	if there == nil || macbook.session(sess.ID) != nil || !buildBox.Move(t.Context(), sess.ID).IsBySleep {
		t.Fatal("the session is not on the build box alone")
	}

	// Awake again, it comes back once its agent pauses.
	buildBox.working = []string{"chat"}
	macbook.Wake(t.Context())
	buildBox.look(t.Context())
	buildBox.Wait()
	if buildBox.session(sess.ID) == nil {
		t.Fatal("it left while its agent worked")
	}
	buildBox.working, macbook.working = nil, nil
	buildBox.look(t.Context())
	buildBox.Wait()
	macbook.Wait()
	if macbook.session(sess.ID) == nil || buildBox.session(sess.ID) != nil {
		t.Errorf("it did not come back: %+v", buildBox.Move(t.Context(), sess.ID))
	}
}

func TestASessionThatDidNotGetAwayGoesOnHere_Sessions_AC561502(t *testing.T) {
	cloud, macbook, buildBox, sess := twoComputers(t)
	macbook.standby = Standby{DaemonID: "build-box"}
	// The connection breaks right after the build box agreed.
	macbook.Host = stopping{macbook, func() { delete(cloud.computers, "build-box") }}
	waiting, isWaiting := make(chan struct{}), false
	macbook.pause = func(ctx context.Context, _ time.Duration) error {
		if !isWaiting {
			isWaiting = true
			close(waiting)
			<-ctx.Done()
		}
		return ctx.Err()
	}
	moved := make(chan int)
	go func() { moved <- macbook.Sleep(t.Context()) }()
	<-waiting
	macbook.Wake(t.Context())
	if n := <-moved; n != 0 {
		t.Errorf("%d sessions moved", n)
	}
	macbook.Wait()
	buildBox.Wait()
	if move := macbook.Move(t.Context(), sess.ID); move == nil || move.Error != "macbook woke up before it was on its way." {
		t.Errorf("move = %+v", move)
	}
	if macbook.session(sess.ID) == nil || macbook.Move(t.Context(), sess.ID).IsLeaving() {
		t.Error("the session is not on the macbook")
	}
}

// stopping runs then when a session is stopped.
type stopping struct {
	*computer
	then func()
}

func (s stopping) Stop(ctx context.Context, sess *models.Session) error {
	s.then()
	return s.computer.Stop(ctx, sess)
}
