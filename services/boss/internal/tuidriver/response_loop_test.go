package tuidriver

import (
	"io"
	"os"
	"testing"
	"time"

	"charm.land/cvt"
)

type responseWriteRecorder struct{ writes []int }

func (p *responseWriteRecorder) Read(_ []byte) (int, error) { return 0, io.EOF }
func (p *responseWriteRecorder) Write(b []byte) (int, error) {
	p.writes = append(p.writes, len(b))
	return len(b), nil
}
func (p *responseWriteRecorder) Close() error { return nil }

// TestResponseLoopForwardsTerminalResponses verifies that responseLoop sends
// emulator-generated terminal responses back to the PTY.
func TestResponseLoopForwardsTerminalResponses(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe: %v", err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()

	emulator := cvt.NewEmulator(80, 24)
	d := &Driver{
		pty:      writer,
		vt:       emulator,
		respDone: make(chan struct{}),
	}
	go d.responseLoop()
	defer func() {
		if closer, ok := emulator.InputPipe().(interface{ Close() error }); ok {
			_ = closer.Close()
		}
		<-d.respDone
	}()

	// CSI 6n asks for the cursor position. The emulator generates a response on
	// its input pipe, which responseLoop must forward to the PTY. Unlike device
	// attributes, this reply does not change as cvt gains features.
	if _, err := emulator.Write([]byte("\x1b[3;7H\x1b[6n")); err != nil {
		t.Fatalf("emulator.Write: %v", err)
	}
	if err := reader.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 64)
	n, err := reader.Read(buf)
	if err != nil {
		t.Fatalf("read forwarded terminal response: %v", err)
	}

	const want = "\x1b[3;7R"
	if got := string(buf[:n]); got != want {
		t.Errorf("forwarded response = %q, want %q", got, want)
	}
}

func TestResponseLoopDoesNotForwardEmptyTerminalResponse(t *testing.T) {
	// A closed emulator returns (0, io.EOF). responseLoop must exit without
	// forwarding an empty response to the PTY.
	emulator := cvt.NewEmulator(80, 24)
	if err := emulator.Close(); err != nil {
		t.Fatalf("Close emulator: %v", err)
	}
	pty := &responseWriteRecorder{}
	d := &Driver{
		pty:      pty,
		vt:       emulator,
		respDone: make(chan struct{}),
	}

	d.responseLoop()

	if len(pty.writes) != 0 {
		t.Fatalf("PTY received empty terminal response: write sizes %v", pty.writes)
	}
}

// TestWaitForPollsAtDocumentedInterval keeps an unmet predicate from spinning
// while it waits for the screen to change.
func TestWaitForPollsAtDocumentedInterval(t *testing.T) {
	d := &Driver{vt: cvt.NewEmulator(80, 24)}
	calls := 0
	if err := d.WaitFor(110*time.Millisecond, func(string) bool {
		calls++
		return false
	}); err == nil {
		t.Fatal("WaitFor returned nil for an unmet predicate")
	}

	// The initial call plus polls at roughly 50 ms and 100 ms are expected.
	// A small allowance tolerates scheduler jitter; a zero-duration mutation
	// would spin thousands of times before the deadline.
	if calls > 4 {
		t.Fatalf("WaitFor evaluated predicate %d times in 110ms; want at most 4", calls)
	}
}
