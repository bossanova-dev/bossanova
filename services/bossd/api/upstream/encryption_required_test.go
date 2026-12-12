package upstream

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/rs/zerolog"
)

func TestSnapshotAdvertisesEncryptionRequired(t *testing.T) {
	t.Run("nil policy fails closed to true", func(t *testing.T) {
		client := NewStreamClient(StreamClientConfig{Logger: zerolog.Nop(), Hostname: "mac-mini"})
		snap, err := client.buildSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !snap.GetIsEncryptionRequired() {
			t.Fatal("nil policy snapshot.IsEncryptionRequired = false, want true")
		}
	})

	t.Run("reflects settings file and fails closed when unreadable", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		t.Setenv("BOSS_SETTINGS_PATH", path)
		policy := NewCloudControlPolicy(zerolog.Nop())
		client := NewStreamClient(StreamClientConfig{Logger: zerolog.Nop(), CloudControl: policy, Hostname: "mac-mini"})

		if !policy.EncryptionRequired() {
			t.Fatal("missing settings: policy.EncryptionRequired() = false, want true")
		}
		snap, err := client.buildSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !snap.GetIsEncryptionRequired() {
			t.Fatal("missing settings: snapshot.IsEncryptionRequired = false, want true")
		}

		var s config.Settings
		config.SetEncryptionRequired(&s, false)
		if err := config.SaveTo(path, s); err != nil {
			t.Fatal(err)
		}
		if policy.EncryptionRequired() {
			t.Fatal("explicit false: policy.EncryptionRequired() = true, want false")
		}
		snap, err = client.buildSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if snap.GetIsEncryptionRequired() {
			t.Fatal("explicit false: snapshot.IsEncryptionRequired = true, want false")
		}

		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		if !policy.EncryptionRequired() {
			t.Fatal("unreadable settings: policy.EncryptionRequired() = false, want true")
		}
		snap, err = client.buildSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !snap.GetIsEncryptionRequired() {
			t.Fatal("unreadable settings: snapshot.IsEncryptionRequired = false, want true")
		}
	})
}

func TestWatchCloudControlResendsOnEncryptionChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "settings.json")
		t.Setenv("BOSS_SETTINGS_PATH", path)
		policy := NewCloudControlPolicy(zerolog.Nop())
		client := NewStreamClient(StreamClientConfig{Logger: zerolog.Nop(), CloudControl: policy, Hostname: "mac-mini"})

		connect, err := client.buildSnapshot(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !connect.GetIsEncryptionRequired() {
			t.Fatalf("connect snapshot.IsEncryptionRequired = false, want true")
		}

		ctx, cancel := context.WithCancel(t.Context())
		out := make(chan *pb.DaemonEvent, 4)
		done := make(chan struct{})
		go func() {
			defer close(done)
			client.watchCloudControl(ctx, connect.GetCloudControl(), connect.GetIsEncryptionRequired(), 0, out)
		}()

		time.Sleep(3 * defaultCloudControlPollInterval)
		synctest.Wait()
		if ev := pendingEvent(out); ev != nil {
			t.Fatalf("unchanged switch re-sent %v", ev)
		}

		var s config.Settings
		config.SetEncryptionRequired(&s, false)
		if err := config.SaveTo(path, s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(defaultCloudControlPollInterval)
		synctest.Wait()
		snap := pendingEvent(out).GetSnapshot()
		if snap == nil || snap.GetIsEncryptionRequired() {
			t.Fatalf("after turning off: snapshot = %v, want IsEncryptionRequired=false", snap)
		}
		time.Sleep(3 * defaultCloudControlPollInterval)
		synctest.Wait()
		if ev := pendingEvent(out); ev != nil {
			t.Fatalf("after turning off: repeated %v", ev)
		}

		config.SetEncryptionRequired(&s, true)
		if err := config.SaveTo(path, s); err != nil {
			t.Fatal(err)
		}
		time.Sleep(defaultCloudControlPollInterval)
		synctest.Wait()
		snap = pendingEvent(out).GetSnapshot()
		if snap == nil || !snap.GetIsEncryptionRequired() {
			t.Fatalf("after turning on: snapshot = %v, want IsEncryptionRequired=true", snap)
		}
		time.Sleep(3 * defaultCloudControlPollInterval)
		synctest.Wait()
		if ev := pendingEvent(out); ev != nil {
			t.Fatalf("after turning on: repeated %v", ev)
		}

		cancel()
		<-done
	})
}
