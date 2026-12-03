package display

import "github.com/recurser/bossalib/kit/vcs"

// ParseRepoNameFromURL extracts the repository name from a git URL.
func ParseRepoNameFromURL(rawURL string) string { return vcs.ParseRepoNameFromURL(rawURL) }
