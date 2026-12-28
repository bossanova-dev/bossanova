package serve

import (
	"os"
	"testing"
)

// Proves sessions.AC552201: what a failed command printed is why it ended.
func TestRunnerSaysWhyACommandEnded_Sessions_AC552201(t *testing.T) {
	r, mux, _, sessions, _ := runnerFixture(t)
	id := sessions.sessions[0].ID
	started, err := r.Start(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	printed := "\x1b[2mvite\x1b[0m starting\r\n10%\r100%\r\n\r\n\x1b[31mError:\x1b[0m port 5173 is already in use\r\n"
	if err := os.WriteFile(mux.opts[0].OutputTail, []byte(printed), 0o600); err != nil {
		t.Fatal(err)
	}
	delete(mux.live, started.TmuxName)
	r.poll(t.Context())
	want := "The command ended by itself:\nvite starting\n100%\nError: port 5173 is already in use"
	if got := r.State(id); got.IsRunning || got.LastError != want {
		t.Fatalf("state=%+v, want error %q", got, want)
	}
}
