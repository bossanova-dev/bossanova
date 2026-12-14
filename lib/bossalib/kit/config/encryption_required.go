package config

import "strings"

// ResolveEncryptionRequired reports whether encryption keys are required for
// cloud access to this machine. A nil (absent) value resolves to true so every
// existing and new install gets the safe default without editing settings.json;
// only an explicit false turns it off. A stored retired "signed" mode, machine
// wide or on any repo grant, keeps it on: that operator asked for device-verified
// control, and signed now resolves to full, which the switch alone guards.
func ResolveEncryptionRequired(s Settings) bool {
	return s.EncryptionRequired == nil || *s.EncryptionRequired || storesSignedCloudControl(s)
}

func storesSignedCloudControl(s Settings) bool {
	if strings.TrimSpace(s.CloudControl) == "signed" {
		return true
	}
	for _, grant := range s.CloudControlRepos {
		if grant.Mode == "signed" {
			return true
		}
	}
	return false
}

// SetEncryptionRequired updates s.EncryptionRequired. Storing true clears the
// pointer to nil (the default, so the key disappears from settings.json);
// storing false records an explicit pointer and rewrites any stored retired
// "signed" mode to full, because a stored signed mode would otherwise keep the
// switch on and silently ignore the operator's request to turn it off.
func SetEncryptionRequired(s *Settings, on bool) {
	if s == nil {
		return
	}
	if on {
		s.EncryptionRequired = nil
		return
	}
	off := false
	s.EncryptionRequired = &off
	if strings.TrimSpace(s.CloudControl) == "signed" {
		s.CloudControl = string(CloudControlFull)
	}
	for i := range s.CloudControlRepos {
		if s.CloudControlRepos[i].Mode == "signed" {
			s.CloudControlRepos[i].Mode = string(CloudControlFull)
		}
	}
}
