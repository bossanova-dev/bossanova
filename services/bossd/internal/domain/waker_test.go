package domain

import "testing"

func TestWaker_CoalescesAndNilSafe(t *testing.T) {
	w := NewWaker()
	w.Wake()
	w.Wake() // second nudge must not block and must coalesce
	<-w.C()
	select {
	case <-w.C():
		t.Fatal("coalesced wakes produced a second signal")
	default:
	}

	var nilWaker *Waker
	nilWaker.Wake()
	if nilWaker.C() != nil {
		t.Fatal("nil Waker must expose a nil channel")
	}
}
