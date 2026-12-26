package ui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/table"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/repomark"
)

const markTestOrigin = "https://github.com/acme/web"

func markTestSession(color string) *pb.Session {
	return &pb.Session{RepoDisplayName: "web", RepoOriginUrl: markTestOrigin, RepoMarkColor: color}
}

func TestSessionRepoIsReadableWithoutColour(t *testing.T) {
	got := SessionRepo(markTestSession("pink"), "web")
	if plain := ansi.Strip(got); plain != "■ web" {
		t.Errorf("uncoloured cell = %q, want the mark then the name", plain)
	}
	if got, want := lipgloss.Width(got), lipgloss.Width(RepoMarkLabel("web")); got != want {
		t.Errorf("cell width = %d, want the label's %d", got, want)
	}
	if got := SessionRepo(&pb.Session{}, ""); got != "" || RepoMarkLabel("") != "" {
		t.Errorf("a session naming no repository drew %q", got)
	}
}

// The colour is the one the web and the Mac pick: the choice where it is known,
// else the default for the repository, however its origin is spelled.
func TestRepoMarkColourFollowsTheSharedRules_Sessions_AC306316(t *testing.T) {
	fallback := repomark.Default(markTestOrigin, "web")
	chosen := "pink"
	if fallback.Color == chosen {
		chosen = "teal"
	}
	byDefault := SessionRepo(markTestSession(""), "web")
	if want := MarkedName(fallback, "web"); byDefault != want {
		t.Errorf("default mark = %q, want %q", byDefault, want)
	}
	if unknown := SessionRepo(markTestSession("chartreuse"), "web"); unknown != byDefault {
		t.Errorf("an unknown colour drew %q, want the default %q", unknown, byDefault)
	}
	if picked := SessionRepo(markTestSession(chosen), "web"); picked == byDefault {
		t.Errorf("choosing %s left the mark as it was: %q", chosen, picked)
	}
	repo := &pb.Repo{DisplayName: "web", OriginUrl: "git@github.com:acme/web.git"}
	if got := RepoName(repo); got != byDefault {
		t.Errorf("a registered repository drew %q, its sessions %q", got, byDefault)
	}
	for _, name := range repomark.Colors() {
		if repoMarkRGB[name] == "" {
			t.Errorf("the terminal has no colour for %q", name)
		}
	}
}

// A selected row is coloured as a whole, so the mark has to hand the row's
// colour back to the name and the cells after it.
func TestTableKeepsTheSelectedRowColouredAfterAMark(t *testing.T) {
	cell := SessionRepo(markTestSession("pink"), "web")
	cols := []table.Column{{Title: "REPO", Width: 8}, {Title: "NAME", Width: 8}}
	m := newVisibleTestTable(cols, []table.Row{{cell, "first"}, {cell, "second"}}, 6)
	m.SetCursor(0)

	lines := strings.Split(m.View(), "\n")
	row := func(name string) string {
		for _, line := range lines {
			if strings.Contains(line, name) {
				return line
			}
		}
		t.Fatalf("no row %q in %q", name, m.View())
		return ""
	}
	after := func(line string) string {
		_, rest, _ := strings.Cut(line, repoMarkGlyph)
		return rest
	}
	if got := after(row("first")); !strings.HasPrefix(got, selectedTextOpen) {
		t.Errorf("selected row after the mark = %q, want the selection colour restored", got)
	}
	if got := after(row("second")); strings.Contains(got, selectedTextOpen) {
		t.Errorf("unselected row after the mark = %q, want no selection colour", got)
	}
}
