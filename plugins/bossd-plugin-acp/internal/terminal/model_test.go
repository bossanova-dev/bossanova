package terminal

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// screen is a model with what it sent and noted.
type screen struct {
	model         tea.Model
	sent, notices []string
}

func newScreen() *screen {
	s := &screen{}
	s.model = newModel("Fake Agent", actions{
		send:   func(text string) { s.sent = append(s.sent, text) },
		notice: func(text string) { s.notices = append(s.notices, text) },
		cancel: func() {}, resize: func(int) {},
	})
	s.model, _ = s.model.Update(stateMsg{})
	return s
}

func (s *screen) enter(text string) {
	for _, r := range text {
		s.model, _ = s.model.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	s.model, _ = s.model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func (s *screen) lastRow() string {
	rows := strings.Split(ansi.Strip(s.model.(model).View().Content), "\n")
	return rows[len(rows)-1]
}

// An answer from the apps is typed as one line with the question's code, and
// counts for that question only.
func TestAnAnswerCountsForItsOwnQuestion(t *testing.T) {
	s := newScreen()
	reply := make(chan state.Answer, 1)
	s.model, _ = s.model.Update(askMsg{code: "abc123", q: state.Question{Text: "Which?", Options: []string{"Red", "Green"}}, reply: reply})
	if !strings.HasPrefix(s.lastRow(), " #abc123 · ") {
		t.Errorf("last row = %q", s.lastRow())
	}
	s.enter("#zzz999=1")
	select {
	case a := <-reply:
		t.Fatalf("answered with another question's code: %v", a)
	default:
	}
	s.enter("#abc123=2")
	if a := <-reply; !slices.Equal(a.Options, []int{1}) {
		t.Errorf("answer = %v", a)
	}
	s.enter("#abc123=2")
	s.enter("hello #abc123=2")
	if len(s.notices) != 1 || !slices.Equal(s.sent, []string{"hello #abc123=2"}) {
		t.Errorf("notices = %q, sent = %q", s.notices, s.sent)
	}
}

// A sign-in link is copied from here, so it must be whole.
func TestAQuestionShowsItsLinkWhole(t *testing.T) {
	link := "https://agent.test/authorize?state=" + strings.Repeat("a", 300)
	m := newMenu("abc123", state.Question{Text: "[Open the page](" + link + ") and sign in.", Options: []string{"Done"}}, nil)
	screen := ansi.Strip(strings.Join(m.view(80, 24), "\n"))
	if !strings.Contains(screen, " Open the page and sign in.\n") || !strings.Contains(strings.ReplaceAll(screen, "\n", ""), link) {
		t.Errorf("screen =\n%s", screen)
	}
}
