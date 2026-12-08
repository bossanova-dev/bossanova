package config

// CloudControlModesByAccess lists the stored modes from most to least access,
// the order every picker and summary presents them in.
var CloudControlModesByAccess = []CloudControlMode{CloudControlFull, CloudControlSigned, CloudControlReadOnly, CloudControlPrivate}

type cloudControlLevel struct{ label, consequence string }

var cloudControlLevels = map[CloudControlMode]cloudControlLevel{
	CloudControlFull:     {"Full access", "Start sessions, type into terminals, run crons"},
	CloudControlSigned:   {"Approved devices only", "Runs a command only if one of your approved devices signed it"},
	CloudControlReadOnly: {"View only", "Watch sessions and terminals; change nothing"},
	CloudControlPrivate:  {"Status only", "Session names and status only; no terminals or transcripts"},
}

// CloudControlLabel names a mode for people. The stored value stays the
// identifier in settings.json; an unknown mode renders as itself.
func CloudControlLabel(mode CloudControlMode) string {
	if level, ok := cloudControlLevels[mode]; ok {
		return level.label
	}
	return string(mode)
}

// CloudControlConsequence is the one-line summary of what the cloud can do
// under mode, or "" for an unknown mode.
func CloudControlConsequence(mode CloudControlMode) string {
	return cloudControlLevels[mode].consequence
}
