package ui

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/repomark"
)

// repoMarkGlyph is what a repository's mark is drawn with: a square, which
// every terminal font has and which no session state uses. A terminal cannot
// draw the mark's icon, so only its colour carries over, and the name beside it
// says which repository it is with or without colour.
const repoMarkGlyph = "■"

// repoMarkRGB is the palette between the web's light and dark values, so each
// reads on either terminal background.
var repoMarkRGB = map[string]string{
	"teal":   "14;154;160",
	"sky":    "43;143;208",
	"blue":   "103;114;216",
	"violet": "158;111;214",
	"plum":   "168;72;143",
	"pink":   "217;86;143",
	"slate":  "113;123;139",
}

// repoMarkClose ends a mark's colour and nothing else, so bold survives it. It
// is spelled so that no other writer emits it: the table swaps it for the
// selected row's colour, which a plain reset would cancel for every later cell.
const repoMarkClose = "\x1b[39;39m"

// mutedRGB is ColorMuted, for the mark on a row that is over.
const mutedRGB = "98;98;98"

func markedName(rgb, name string) string {
	return "\x1b[38;2;" + rgb + "m" + repoMarkGlyph + repoMarkClose + " " + name
}

// RepoMarkLabel is the uncoloured text of a repository behind its mark: what a
// column measures, and what a row that is muted as a whole renders. An empty
// name has no mark.
func RepoMarkLabel(name string) string {
	if name == "" {
		return ""
	}
	return repoMarkGlyph + " " + name
}

// MarkedName is name behind mark's colour.
func MarkedName(mark repomark.Mark, name string) string {
	return markedName(repoMarkRGB[mark.Color], name)
}

// SessionRepo is a session's repository name behind its mark. rendered is the
// name as the row styles it.
func SessionRepo(sess *pb.Session, rendered string) string {
	if sess.GetRepoDisplayName() == "" {
		return rendered
	}
	mark := repomark.Resolve(sess.GetRepoOriginUrl(), sess.GetRepoDisplayName(), sess.GetRepoMarkColor(), sess.GetRepoMarkIcon())
	return markedName(repoMarkRGB[mark.Color], rendered)
}

// MutedSessionRepo is SessionRepo on a row that is over, whose mark fades with
// the rest of it.
func MutedSessionRepo(sess *pb.Session, rendered string) string {
	if sess.GetRepoDisplayName() == "" {
		return rendered
	}
	return markedName(mutedRGB, rendered)
}

// RepoName is a registered repository's name behind its mark.
func RepoName(repo *pb.Repo) string {
	if repo.GetDisplayName() == "" {
		return ""
	}
	mark := repomark.Resolve(repo.GetOriginUrl(), repo.GetDisplayName(), repo.GetMarkColor(), repo.GetMarkIcon())
	return markedName(repoMarkRGB[mark.Color], repo.GetDisplayName())
}
