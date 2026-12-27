package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/recurser/bossd-plugin-acp/internal/client"
	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func TestAFinishedTurnTellsBossd(t *testing.T) {
	calls := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls <- r.Header.Get("Authorization") + " " + string(body)
	}))
	t.Cleanup(srv.Close)
	dir := state.Dir(t.TempDir())
	if err := dir.SaveHook("/work", state.Hook{URL: srv.URL, Token: "t"}); err != nil {
		t.Fatal(err)
	}
	c := &chat{opts: client.Options{Dir: dir, WorkDir: "/work"}, queue: []string{"next"}}
	c.report(state.TurnEnd{})
	if len(calls) != 0 {
		t.Fatal("reported a run as finished with a message still queued")
	}
	c.queue = nil
	c.report(state.TurnEnd{Error: "boom"})
	if len(calls) != 1 {
		t.Fatal("the finished run was not reported")
	}
	if got := <-calls; got != `Bearer t {"exit_error":"boom"}` {
		t.Fatalf("reported %q", got)
	}
}
