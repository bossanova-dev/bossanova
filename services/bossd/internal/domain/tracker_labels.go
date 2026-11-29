package domain

type TrackerLabelReport struct {
	Tracker    string
	Repository string
	Gap        string
	Created    []string
	Missing    []string
}
