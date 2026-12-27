package client

import (
	"errors"
	"syscall"
)

// watchersUsedUp reports whether this person's programs hold every file watcher
// Linux allows them, 128 by default. OpenCode and Kilo then never open a
// session, and say nothing.
func watchersUsedUp() bool {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC)
	if err != nil {
		return errors.Is(err, syscall.EMFILE)
	}
	_ = syscall.Close(fd)
	return false
}
