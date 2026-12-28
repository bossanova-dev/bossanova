package main

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/recurser/bossalib/kit/config"
)

// appleDeveloperTools are where git comes from on a Mac that has Apple's
// developer tools: the command line tools, the folder xcode-select was given,
// and Xcode.
var appleDeveloperTools = []string{
	"/Library/Developer/CommandLineTools/usr/bin/git",
	"/var/db/xcode_select_link",
	"/Applications/Xcode.app",
}

// useBundledGit points macOS's git at the one the Mac app brought
// (services/macos/Sources/BossDaemon/BundledGit.swift) when the Mac has no
// other: /usr/bin/git there is a stub that opens Apple's installer. It has to
// run before bossd starts anything, so that agents inherit it too.
func useBundledGit() {
	if runtime.GOOS != "darwin" || os.Getenv("DEVELOPER_DIR") != "" {
		return
	}
	data, err := config.DefaultAppDataDir()
	if err != nil {
		return
	}
	if dir := bundledGitDir(data, appleDeveloperTools); dir != "" {
		_ = os.Setenv("DEVELOPER_DIR", dir)
	}
}

// bundledGitDir returns the app's own developer folder under data, or "" when
// it is absent or one of apples exists.
func bundledGitDir(data string, apples []string) string {
	for _, path := range apples {
		if _, err := os.Lstat(path); err == nil {
			return ""
		}
	}
	dir := filepath.Join(data, "developer")
	if _, err := os.Stat(filepath.Join(dir, "usr", "bin", "xcrun")); err != nil {
		return ""
	}
	return dir
}
