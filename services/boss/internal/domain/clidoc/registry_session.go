package clidoc

func sessionProse() map[string]Prose {
	return map[string]Prose{
		"boss session split": splitDoc,
		"boss session fold":  foldDoc,
		"boss session move":  moveDoc,
		"boss session pause": {
			Long:     "Pause automatic repair on one session until it is resumed. Manual repair still runs. A repair already running keeps going; Retry or run resume also releases the hold. Other sessions in the repository keep repairing. Repeating the command is safe.",
			Examples: []Example{{Command: "boss session pause abc123"}, {Command: "boss session pause abc123 --json"}},
		},
		"boss session resume": {
			Long:     "Resume automatic repair on a paused session. Repeating the command is safe. The repository automatic repair setting still applies.",
			Examples: []Example{{Command: "boss session resume abc123"}, {Command: "boss session resume abc123 --json"}},
		},
	}
}
