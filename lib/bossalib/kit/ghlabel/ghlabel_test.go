package ghlabel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var _ Creator = Client{}

func TestClientList(t *testing.T) {
	t.Run("parses names and passes expected args", func(t *testing.T) {
		var gotArgs []string
		c := Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				gotArgs = append([]string(nil), args...)
				return []byte(`[{"name":"boss:todo"},{"name":"agent-build"}]`), nil
			},
		}
		got, err := c.List(context.Background(), "owner/repo")
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		wantArgs := []string{"label", "list", "--repo", "owner/repo", "--limit", "1000", "--json", "name"}
		if !slices.Equal(gotArgs, wantArgs) {
			t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
		}
		want := []string{"boss:todo", "agent-build"}
		if !slices.Equal(got, want) {
			t.Fatalf("names = %v, want %v", got, want)
		}
	})

	t.Run("errors on 1000-entry truncated listing", func(t *testing.T) {
		entries := make([]map[string]string, 1000)
		for i := range entries {
			entries[i] = map[string]string{"name": fmt.Sprintf("label-%d", i)}
		}
		payload, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				return payload, nil
			},
		}
		_, err = c.List(context.Background(), "owner/repo")
		want := "GitHub label listing truncated at 1000; nothing written"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("errors on unreadable json", func(t *testing.T) {
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				return []byte("not-json"), nil
			},
		}
		_, err := c.List(context.Background(), "owner/repo")
		want := "unreadable GitHub labels"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("returns expected error text on gh failure", func(t *testing.T) {
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				return nil, errors.New("exit status 1")
			},
		}
		_, err := c.List(context.Background(), "owner/repo")
		want := "list GitHub labels failed; check gh repository access"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("expired context returns deadline error without running gh", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		called := false
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				called = true
				return nil, nil
			},
		}
		_, err := c.List(ctx, "owner/repo")
		if called {
			t.Fatal("Run invoked on expired context")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestClientCreate(t *testing.T) {
	t.Run("succeeds directly without re-listing", func(t *testing.T) {
		var calls [][]string
		c := Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				calls = append(calls, append([]string(nil), args...))
				return nil, nil
			},
		}
		if err := c.Create(context.Background(), "owner/repo", "boss:todo"); err != nil {
			t.Fatalf("Create: %v", err)
		}
		if len(calls) != 1 {
			t.Fatalf("calls = %v, want 1 call", calls)
		}
		want := []string{"label", "create", "boss:todo", "--repo", "owner/repo"}
		if !slices.Equal(calls[0], want) {
			t.Fatalf("call[0] = %v, want %v", calls[0], want)
		}
	})

	t.Run("idempotent when re-list finds label case-insensitively", func(t *testing.T) {
		var calls int
		c := Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				calls++
				if len(args) >= 2 && args[1] == "create" {
					return nil, errors.New("label already exists")
				}
				return []byte(`[{"name":"Boss:Todo"}]`), nil
			},
		}
		if err := c.Create(context.Background(), "owner/repo", "boss:todo"); err != nil {
			t.Fatalf("Create: %v", err)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want 2 (create + re-list)", calls)
		}
	})

	t.Run("fails with expected text when label absent after re-list", func(t *testing.T) {
		c := Client{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[1] == "create" {
					return nil, errors.New("forbidden")
				}
				return []byte(`[{"name":"other"}]`), nil
			},
		}
		err := c.Create(context.Background(), "owner/repo", "boss:todo")
		want := `create GitHub label "boss:todo" failed; check gh repository write access`
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("fails with expected text when re-list also fails", func(t *testing.T) {
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				return nil, errors.New("exit status 1")
			},
		}
		err := c.CreateLabel(context.Background(), "owner/repo", "agent-build")
		want := `create GitHub label "agent-build" failed; check gh repository write access`
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("expired context returns deadline error without running gh", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		called := false
		c := Client{
			Run: func(_ context.Context, _ ...string) ([]byte, error) {
				called = true
				return nil, nil
			},
		}
		err := c.Create(ctx, "owner/repo", "boss:todo")
		if called {
			t.Fatal("Run invoked on expired context")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
	})
}

func TestMissing(t *testing.T) {
	required := []string{"boss:unplanned", "boss:todo", "agent-build", "boss:priority-1"}
	existing := []string{"BOSS:TODO", "unrelated", "Agent-Build"}
	got := Missing(required, existing)
	want := []string{"boss:unplanned", "boss:priority-1"}
	if !slices.Equal(got, want) {
		t.Fatalf("Missing = %v, want %v", got, want)
	}

	if got := Missing(required, []string{"boss:unplanned", "BOSS:TODO", "AGENT-BUILD", "BOSS:PRIORITY-1"}); len(got) != 0 {
		t.Fatalf("Missing(all present) = %v, want empty", got)
	}
}

type stubCreator struct {
	failOn  string
	failErr error
	created []string
}

func (s *stubCreator) CreateLabel(_ context.Context, _, name string) error {
	if name == s.failOn {
		return s.failErr
	}
	s.created = append(s.created, name)
	return nil
}

func TestCreateMissing(t *testing.T) {
	t.Run("creates all labels in order", func(t *testing.T) {
		w := &stubCreator{}
		names := []string{"boss:unplanned", "boss:todo", "agent-build"}
		got, err := CreateMissing(context.Background(), w, "owner/repo", names)
		if err != nil {
			t.Fatalf("CreateMissing: %v", err)
		}
		if !slices.Equal(got, names) || !slices.Equal(w.created, names) {
			t.Fatalf("got=%v created=%v, want %v", got, w.created, names)
		}
	})

	t.Run("stops at first failure and returns earlier names", func(t *testing.T) {
		boom := errors.New("write denied")
		w := &stubCreator{failOn: "agent-build", failErr: boom}
		names := []string{"boss:unplanned", "boss:todo", "agent-build", "boss:priority-1"}
		got, err := CreateMissing(context.Background(), w, "owner/repo", names)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
		want := []string{"boss:unplanned", "boss:todo"}
		if !slices.Equal(got, want) || !slices.Equal(w.created, want) {
			t.Fatalf("got=%v created=%v, want %v", got, w.created, want)
		}
	})

	t.Run("expired context stops before creating labels", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		w := &stubCreator{}
		got, err := CreateMissing(ctx, w, "owner/repo", []string{"boss:todo"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		if len(got) != 0 || len(w.created) != 0 {
			t.Fatalf("got=%v created=%v, want empty", got, w.created)
		}
	})
}

func TestMissingRemedy(t *testing.T) {
	got := MissingRemedy([]string{"boss:unplanned", "agent-build"})
	want := "GitHub labels missing: boss:unplanned, agent-build; run boss init --merge --create-labels"
	if got != want {
		t.Fatalf("MissingRemedy = %q, want %q", got, want)
	}
	if got := MissingRemedy(nil); got != "" {
		t.Fatalf("MissingRemedy(nil) = %q, want empty", got)
	}
	if !strings.Contains(MissingRemedy([]string{"a"}), "boss init --merge --create-labels") {
		t.Fatalf("remedy missing fix command")
	}
}
