package main

import (
	"testing"
	"time"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/status"
)

func TestCronChatActivity(t *testing.T) {
	tracker := status.NewTracker()
	read := cronChatActivity(tracker)
	if got := read("unreported"); got != cron.ChatActivityFree {
		t.Errorf("unreported chat = %v, want free", got)
	}
	for reported, want := range map[bossanovav1.ChatStatus]cron.ChatActivity{
		bossanovav1.ChatStatus_CHAT_STATUS_WORKING:  cron.ChatActivityWorking,
		bossanovav1.ChatStatus_CHAT_STATUS_LIMITED:  cron.ChatActivityWorking,
		bossanovav1.ChatStatus_CHAT_STATUS_QUESTION: cron.ChatActivityAsking,
		bossanovav1.ChatStatus_CHAT_STATUS_IDLE:     cron.ChatActivityFree,
		bossanovav1.ChatStatus_CHAT_STATUS_WAITING:  cron.ChatActivityFree,
		bossanovav1.ChatStatus_CHAT_STATUS_STOPPED:  cron.ChatActivityFree,
	} {
		tracker.Update("chat", reported, time.Now())
		if got := read("chat"); got != want {
			t.Errorf("%s = %v, want %v", reported, got, want)
		}
	}
}
