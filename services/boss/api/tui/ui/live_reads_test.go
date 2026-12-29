package ui

import (
	"testing"
	"time"
)

func TestLiveReads_ReadsOnAChangeAndRarelyWithoutOne_Sessions_AC558202(t *testing.T) {
	last := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	live := LiveReads{On: true}
	if live.PollDue(true, last, last.Add(14*time.Second)) || !live.PollDue(true, last, last.Add(15*time.Second)) {
		t.Fatal("while changes are reported the timer reads only every 15 seconds")
	}
	if due, _ := live.Changed(true, last, last.Add(2*time.Second)); !due {
		t.Fatal("a change after a quiet moment is read at once")
	}
	due, wait := live.Changed(true, last, last.Add(300*time.Millisecond))
	if due || wait != 700*time.Millisecond {
		t.Fatalf("a change just after a read: due %v, wait %s; want a read 700ms later", due, wait)
	}
	if due, wait := live.Changed(true, last, last.Add(600*time.Millisecond)); due || wait != 0 {
		t.Fatalf("a second change before it: due %v, wait %s; want no second read", due, wait)
	}
	if due, _ := live.Changed(true, last, last.Add(time.Second)); !due {
		t.Fatal("the read is due after its wait")
	}
	if !(LiveReads{}).PollDue(true, last, last) {
		t.Fatal("without reported changes a focused view reads on every tick")
	}
}
