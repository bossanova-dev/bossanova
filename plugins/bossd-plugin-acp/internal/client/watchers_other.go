//go:build !linux

package client

func watchersUsedUp() bool { return false }
