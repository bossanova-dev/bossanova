package config

// SleepMove says what happens to working sessions when this computer sleeps.
type SleepMove struct {
	// DaemonID is the computer where they go on. Empty means they stop.
	DaemonID string `json:"daemon_id,omitempty"`
	// KeepCopyReady sends them there as they go. Absent means on.
	KeepCopyReady *bool `json:"keep_copy_ready,omitempty"`
	// ComeBack takes them back once this computer is awake and they pause.
	ComeBack bool `json:"come_back,omitempty"`
}

// KeepsCopy resolves KeepCopyReady.
func (s SleepMove) KeepsCopy() bool { return s.KeepCopyReady == nil || *s.KeepCopyReady }
