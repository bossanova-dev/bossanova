package config

// ResolveEncryptionRequired reports whether encryption keys are required for
// cloud access to this machine. A nil (absent) value resolves to true so every
// existing and new install gets the safe default without editing settings.json;
// only an explicit false turns it off.
func ResolveEncryptionRequired(s Settings) bool {
	return s.EncryptionRequired == nil || *s.EncryptionRequired
}

// SetEncryptionRequired updates s.EncryptionRequired. Storing true clears the
// pointer to nil (the default, so the key disappears from settings.json);
// storing false records an explicit pointer.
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
}
