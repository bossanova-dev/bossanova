package domain

type TrackerDetectionRequest struct {
	Dir             string
	HasLinearKey    bool
	TrackerOverride string
	Home            string
}

type TrackerDetection struct {
	Tracker          string
	Reason           string
	GitHubRepository string
}
