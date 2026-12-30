package projectconfig

import (
	"errors"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Archive holds what may be left behind when a session's worktree goes.
type Archive struct {
	// Git-ignored paths a session leaves behind when it moves to another
	// computer, such as generated files. Archiving deletes every git-ignored
	// file, listed or not. Only the file on the repository's default branch is
	// read. Each path is relative to the repository root, * matches within one name, ** matches
	// any number of directories, and a directory covers everything in it. A
	// pattern that could match everything is refused.
	DeletablePaths []string `json:"deletablePaths,omitempty"`
}

// Clone returns a deep copy of a, or nil when a is nil.
func (a *Archive) Clone() *Archive {
	if a == nil {
		return nil
	}
	return &Archive{DeletablePaths: slices.Clone(a.DeletablePaths)}
}

// DeletablePathsIn returns the deletable patterns of a project config file. A
// file that cannot be decoded, or that holds any pattern
// CheckDeletablePath refuses, allows nothing.
func DeletablePathsIn(data []byte) []string {
	cfg, _, err := Decode(data)
	if err != nil || cfg.Archive == nil {
		return nil
	}
	for _, pattern := range cfg.Archive.DeletablePaths {
		if CheckDeletablePath(pattern) != nil {
			return nil
		}
	}
	return cfg.Archive.DeletablePaths
}

// CheckDeletablePath says why pattern may not name deletable paths, or nil.
func CheckDeletablePath(pattern string) error {
	switch {
	case strings.HasPrefix(pattern, "/"):
		return errors.New("must be relative to the repository root, without a leading /")
	case strings.HasPrefix(pattern, "!"):
		return errors.New("must not be a negation")
	case strings.Contains(pattern, `\`):
		return errors.New("must use / between names, and no backslash")
	}
	// One name that is partly spelled out keeps a pattern from matching
	// everything, so *, **, *.* and */* are all refused.
	named := false
	for segment := range strings.SplitSeq(strings.TrimSuffix(pattern, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New(`must not be empty, ".", ".." or hold an empty name`)
		}
		if _, err := path.Match(segment, ""); err != nil {
			return errors.New("is not a valid pattern")
		}
		named = named || spellsAName(segment)
	}
	if !named {
		return errors.New("must spell out part of a name; it could match everything")
	}
	return nil
}

// spellsAName reports whether segment holds a letter or digit outside its
// wildcards and character classes.
func spellsAName(segment string) bool {
	inClass := false
	for _, r := range segment {
		switch {
		case r == '[':
			inClass = true
		case r == ']':
			inClass = false
		case !inClass && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			return true
		}
	}
	return false
}

// MatchesDeletablePath reports whether one of the patterns covers rel, a
// slash-separated path relative to the repository root, or a directory it is in.
// isDir says whether rel itself is a directory. The patterns must have passed
// CheckDeletablePath.
func MatchesDeletablePath(patterns []string, rel string, isDir bool) bool {
	names := strings.Split(rel, "/")
	for _, pattern := range patterns {
		directoryOnly := strings.HasSuffix(pattern, "/")
		segments := strings.Split(strings.TrimSuffix(pattern, "/"), "/")
		for n := 1; n <= len(names); n++ {
			if directoryOnly && n == len(names) && !isDir {
				continue
			}
			if matchSegments(segments, names[:n]) {
				return true
			}
		}
	}
	return false
}

func matchSegments(pattern, names []string) bool {
	if len(pattern) == 0 {
		return len(names) == 0
	}
	if pattern[0] == "**" {
		for i := range len(names) + 1 {
			if matchSegments(pattern[1:], names[i:]) {
				return true
			}
		}
		return false
	}
	if len(names) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], names[0])
	return err == nil && ok && matchSegments(pattern[1:], names[1:])
}
