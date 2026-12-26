// Package repomark chooses the small colour and icon mark shown before a
// repository's name. The default comes from a stable hash of the repository's
// owner and name, so every device draws the same mark without a write; a
// person's choice replaces either half.
//
// The web (services/web/src/shared/lib/repoMark.ts) and the Mac
// (lib/bossanova-kit/Sources/BossCore/RepoMark.swift) compute the same thing;
// testdata/vectors.json holds all three to one answer.
package repomark

import (
	"hash/fnv"
	"slices"
	"strings"
)

// The palette holds token names, never colour values: each client maps a name
// to its own light and dark token. It leaves out the greens, reds and ambers
// that session states use.
var colors = []string{"teal", "sky", "blue", "violet", "plum", "pink", "slate"}

// The icons are names from the line-icon set the web and the Mac share.
var icons = []string{"bolt", "sparkle", "layers", "terminal", "bookmark", "key", "card", "tag", "repo", "chat", "computer", "members"}

// Colors returns the palette's names in order.
func Colors() []string { return slices.Clone(colors) }

// Icons returns the icon names in order.
func Icons() []string { return slices.Clone(icons) }

// Mark is a repository's colour and icon names.
type Mark struct {
	Color string
	Icon  string
}

const asciiSpace = " \t\r\n"

// asciiLower lowercases A to Z only, which every client does alike.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

// originPath is the path part of an origin URL: "" for a local path, a file URL
// or a bare name.
func originPath(origin string) string {
	if scheme, rest, ok := strings.Cut(origin, "://"); ok {
		if scheme == "file" {
			return ""
		}
		_, path, _ := strings.Cut(rest, "/")
		return path
	}
	// scp form: user@host:owner/name.
	if host, path, ok := strings.Cut(origin, ":"); ok && host != "" && !strings.Contains(host, "/") {
		return path
	}
	// host/owner/name, as clients key a repository.
	host, path, ok := strings.Cut(origin, "/")
	if ok && !strings.HasPrefix(host, ".") && strings.Contains(host, ".") && strings.Contains(path, "/") {
		return path
	}
	return ""
}

// Key is what the default mark hashes: the lowercased owner/name of originURL,
// or the lowercased display name of a repository with no hosted origin.
func Key(originURL, displayName string) string {
	path := originPath(asciiLower(strings.Trim(originURL, asciiSpace)))
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = strings.Trim(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	segments := strings.Split(path, "/")
	if len(segments) >= 2 && !slices.Contains(segments, "") {
		return path
	}
	return asciiLower(strings.Trim(displayName, asciiSpace))
}

// Default is the mark a repository has until a person chooses one.
func Default(originURL, displayName string) Mark {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(Key(originURL, displayName)))
	sum := hash.Sum32()
	count := uint32(len(colors))
	return Mark{Color: colors[sum%count], Icon: icons[(sum/count)%uint32(len(icons))]}
}

// Resolve is the mark to draw: each chosen name this build knows, else the
// default for that half.
func Resolve(originURL, displayName, color, icon string) Mark {
	mark := Default(originURL, displayName)
	if IsColor(color) {
		mark.Color = color
	}
	if IsIcon(icon) {
		mark.Icon = icon
	}
	return mark
}

// IsColor reports whether name is in the palette.
func IsColor(name string) bool { return slices.Contains(colors, name) }

// IsIcon reports whether name is one of the icons.
func IsIcon(name string) bool { return slices.Contains(icons, name) }

// maxNameLength bounds a stored name.
const maxNameLength = 32

// IsStorable reports whether name may be saved as a mark colour or icon: empty
// (the default) or lowercase words joined by hyphens. A name this build does
// not know is stored, so a newer client's choice survives an older daemon,
// while a hex value or a sentence is refused.
func IsStorable(name string) bool {
	if name == "" {
		return true
	}
	if len(name) > maxNameLength {
		return false
	}
	for word := range strings.SplitSeq(name, "-") {
		if word == "" || strings.ContainsFunc(word, func(r rune) bool { return r < 'a' || r > 'z' }) {
			return false
		}
	}
	return true
}
