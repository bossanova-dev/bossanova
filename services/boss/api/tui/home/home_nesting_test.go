package home

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

type familySession func(*pb.Session)

func under(parent string) familySession {
	return func(s *pb.Session) { s.ParentSessionId = &parent }
}

func onTicket(s *pb.Session) {
	ticket := "ABC-9"
	s.ParentTrackerId = &ticket
}

func asks(s *pb.Session) {
	s.Attention = &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_QUESTION, Sentence: "Which one?"}
}

func inRepo(name string) familySession {
	return func(s *pb.Session) { s.RepoDisplayName = name }
}

func familyMember(id string, with ...familySession) *pb.Session {
	s := &pb.Session{
		Id: id, Title: "Title " + id, RepoDisplayName: "web",
		Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, ProgressLabel: "building"},
	}
	for _, apply := range with {
		apply(s)
	}
	return s
}

// nestedHome is a board with a parent session, two quiet sub-sessions, one
// that needs the person, and a session on its own.
func nestedHome(t *testing.T, sessions ...*pb.Session) Model {
	t.Helper()
	if len(sessions) == 0 {
		sessions = []*pb.Session{
			familyMember("epic"),
			familyMember("tax", under("epic")),
			familyMember("refunds", under("epic"), asks),
			familyMember("schema", under("epic")),
			familyMember("lone"),
		}
	}
	h := NewModel(newMoveStubClient(), context.Background(), nil)
	h.Loading, h.RepoCount = false, 1
	h.Width, h.Height = 80, 40
	h.Sessions = sessions
	h.BuildTableRows()
	return h
}

func press(t *testing.T, h Model, keys ...tea.KeyMsg) Model {
	t.Helper()
	for _, msg := range keys {
		model, _ := h.HandleKey(msg)
		h = model.(Model)
	}
	return h
}

// drawn lists the board's selectable rows top to bottom: a session by id, a
// parent row with none by "parent", each "in <parent>" crumb after its row.
func drawn(h Model) []string {
	var out []string
	for _, e := range h.entries() {
		name := "parent"
		if e.sess != nil {
			name = e.sess.GetId()
		}
		if e.nested {
			name = "  " + name
		}
		if e.crumb != "" {
			name += " in " + e.crumb
		}
		out = append(out, name)
	}
	return out
}

func assertDrawn(t *testing.T, h Model, want ...string) {
	t.Helper()
	if got := drawn(h); !slices.Equal(got, want) {
		t.Fatalf("rows\n got %q\nwant %q\n%s", got, want, ansi.Strip(h.boardView()))
	}
}

func selectRow(t *testing.T, h Model, id string) Model {
	t.Helper()
	row, ok := h.TableCursorForSessionID(id)
	if !ok {
		t.Fatalf("%s is not drawn: %q", id, drawn(h))
	}
	h.moveCursor(row)
	return h
}

func poll(t *testing.T, h Model, sessions ...*pb.Session) Model {
	t.Helper()
	model, _ := h.ApplySessionList(SessionListMsg{Sessions: sessions})
	return model.(Model)
}

func TestNestedBoardPullsWhatNeedsThePersonOutOfItsParent_Sessions_AC306327(t *testing.T) {
	h := nestedHome(t)
	assertDrawn(t, h, "refunds in Title epic", "epic", "  tax", "  schema", "lone")
	screen := ansi.Strip(h.boardView())
	for _, want := range []string{"in Title epic", "0 of 3 merged · 1 need", "1 in NEEDS YOU"} {
		if !strings.Contains(screen, want) {
			t.Errorf("missing %q in:\n%s", want, screen)
		}
	}
}

func TestFoldedParentKeepsWhatNeedsThePerson_Sessions_AC306327(t *testing.T) {
	for _, grouping := range []string{config.GroupByStatus, config.GroupByNone, config.GroupByRepository} {
		t.Run(grouping, func(t *testing.T) {
			h := nestedHome(t)
			h.Settings.HomeGroupBy = grouping
			h.BuildTableRows()
			h = press(t, selectRow(t, h, "epic"), specialKeyPress(tea.KeyLeft))
			got := drawn(h)
			if !slices.ContainsFunc(got, func(row string) bool { return strings.Contains(row, "refunds") }) {
				t.Fatalf("folding hid the sub-session that needs the person: %q", got)
			}
			if slices.Contains(got, "  tax") {
				t.Fatalf("folding left a quiet sub-session: %q", got)
			}
			if h.SelectedSessionID() != "epic" {
				t.Fatalf("selected %q after folding, want the parent", h.SelectedSessionID())
			}
		})
	}
}

func TestFoldingFromASubSessionReturnsTheCursorToItsParent(t *testing.T) {
	h := press(t, selectRow(t, nestedHome(t), "schema"), specialKeyPress(tea.KeyLeft))
	assertDrawn(t, h, "refunds in Title epic", "epic", "lone")
	if h.SelectedSessionID() != "epic" {
		t.Fatalf("selected %q, want epic", h.SelectedSessionID())
	}
	h = press(t, h, specialKeyPress(tea.KeyRight))
	assertDrawn(t, h, "refunds in Title epic", "epic", "  tax", "  schema", "lone")
}

func TestATicketWithNoSessionHasARowThatFolds_Sessions_AC306326(t *testing.T) {
	h := nestedHome(t,
		familyMember("lone"),
		familyMember("a", onTicket),
		familyMember("b", onTicket),
	)
	assertDrawn(t, h, "lone", "parent", "  a", "  b")
	h = press(t, h, specialKeyPress(tea.KeyDown))
	if h.SelectedSession() != nil || h.SelectedParent() == "" {
		t.Fatalf("the ticket row is not selectable: %q", h.SelectedSessionID())
	}
	h = press(t, h, specialKeyPress(tea.KeyEnter))
	assertDrawn(t, h, "lone", "parent")
	h = press(t, h, specialKeyPress(tea.KeyEnter))
	assertDrawn(t, h, "lone", "parent", "  a", "  b")

	// A poll keeps the cursor on the ticket row.
	h = poll(t, h, h.Sessions...)
	if h.SelectedParent() == "" {
		t.Fatalf("a poll moved the cursor off the ticket row to %q", h.SelectedSessionID())
	}
}

func TestNestingIsOneLevelAndNeedsAListedParent(t *testing.T) {
	h := nestedHome(t,
		familyMember("top"),
		familyMember("child", under("top")),
		familyMember("grandchild", under("child")),
		familyMember("orphan", under("missing")),
	)
	assertDrawn(t, h, "top", "  child", "grandchild", "orphan")
}

func TestSubSessionsFlatAndHidden(t *testing.T) {
	h := nestedHome(t)
	h.Settings.HomeSubSessions = config.SubSessionsFlat
	h.BuildTableRows()
	assertDrawn(t, h, "refunds in Title epic", "epic", "tax in Title epic", "schema in Title epic", "lone")

	h.Settings.HomeSubSessions = config.SubSessionsHidden
	h.BuildTableRows()
	assertDrawn(t, h, "refunds in Title epic", "epic", "lone")
}

func TestAParentThatNeedsThePersonCarriesTheRollupWithNothingElseToNest(t *testing.T) {
	h := nestedHome(t, familyMember("epic", asks), familyMember("child", under("epic"), asks))
	assertDrawn(t, h, "epic", "child in Title epic")

	h = nestedHome(t, familyMember("epic", asks), familyMember("child", under("epic")))
	assertDrawn(t, h, "epic", "parent", "  child")
}

func TestGroupingSplitsAParentAcrossRepositories(t *testing.T) {
	h := nestedHome(t,
		familyMember("epic", inRepo("web")),
		familyMember("near", under("epic"), inRepo("web")),
		familyMember("far", under("epic"), inRepo("api")),
	)
	h.Settings.HomeGroupBy = config.GroupByRepository
	h.BuildTableRows()
	assertDrawn(t, h, "parent", "  far", "epic", "  near")

	h.Settings.HomeGroupBy = config.GroupByParent
	h.BuildTableRows()
	assertDrawn(t, h, "epic", "near", "far")
}

func TestSearchMatchingOnlyASubSessionShowsItUnderItsParent(t *testing.T) {
	h := press(t, nestedHome(t), keyPress('/'), keyPress('s'), keyPress('c'), keyPress('h'))
	assertDrawn(t, h, "parent", "  schema")
	if h.SelectedSessionID() != "schema" {
		t.Fatalf("selected %q, want the match", h.SelectedSessionID())
	}
	// The rollup still counts what the search leaves out.
	if screen := ansi.Strip(h.boardView()); !strings.Contains(screen, "0 of 3 merged") {
		t.Errorf("rollup lost sub-sessions:\n%s", screen)
	}
}

func TestCursorFollowsItsSessionWhenAPollMovesIt_Sessions_AC306326(t *testing.T) {
	h := selectRow(t, nestedHome(t), "schema")
	// schema now needs the person, so it leaves its parent for NEEDS YOU.
	h = poll(t, h,
		familyMember("epic"), familyMember("tax", under("epic")),
		familyMember("refunds", under("epic")),
		familyMember("schema", under("epic"), asks), familyMember("lone"),
	)
	if h.SelectedSessionID() != "schema" {
		t.Fatalf("selected %q, want schema: %q", h.SelectedSessionID(), drawn(h))
	}
	// Folding the parent and then losing the need hides the row: the cursor
	// goes to the parent holding it, not to a neighbour.
	h = press(t, selectRow(t, h, "epic"), specialKeyPress(tea.KeyLeft))
	h = selectRow(t, h, "schema")
	h = poll(t, h,
		familyMember("epic"), familyMember("tax", under("epic")),
		familyMember("refunds", under("epic")),
		familyMember("schema", under("epic")), familyMember("lone"),
	)
	if h.SelectedSessionID() != "epic" {
		t.Fatalf("selected %q, want the parent: %q", h.SelectedSessionID(), drawn(h))
	}
}

func TestReturningToAFoldedSubSessionUnfoldsItsParent(t *testing.T) {
	h := press(t, selectRow(t, nestedHome(t), "epic"), specialKeyPress(tea.KeyLeft))
	h.HighlightSessionID = "tax"
	h = poll(t, h, h.Sessions...)
	if h.SelectedSessionID() != "tax" {
		t.Fatalf("selected %q, want tax: %q", h.SelectedSessionID(), drawn(h))
	}
}

// Every line the board draws fits an 80-column terminal, and the arrows walk
// exactly the selectable rows.
func TestNestedBoardFitsEightyColumns(t *testing.T) {
	long := familyMember("epic")
	long.Title = strings.Repeat("Rework the billing flow ", 4)
	h := nestedHome(t, long,
		familyMember("refunds", under("epic"), asks),
		familyMember("tax", under("epic")),
	)
	for _, line := range strings.Split(h.RenderSessionTable(), "\n") {
		if width := ansi.StringWidth(line); width > h.Width {
			t.Errorf("line is %d wide: %q", width, ansi.Strip(line))
		}
	}
	for _, r := range ansi.Strip(h.boardView()) {
		if r >= overlayBase && r < overlayBase+0x100 {
			t.Fatalf("an overlay marker reached the screen:\n%s", ansi.Strip(h.boardView()))
		}
	}
	rows := h.primarySessionRows()
	for _, want := range rows {
		if got := h.Table.Cursor(); got != want {
			t.Fatalf("cursor on row %d, want %d", got, want)
		}
		h = press(t, h, specialKeyPress(tea.KeyDown))
	}
}

func TestMoveStepsASubSessionPastItsSibling(t *testing.T) {
	h := selectRow(t, nestedHome(t), "schema")
	// tax and schema are drawn together, with refunds between them in the
	// daemon's order, so one press is two requests.
	stub := h.Client.(*moveStubClient)
	h, cmd := h.moveSelectedSession(pb.MoveDirection_MOVE_DIRECTION_UP)
	for cmd != nil {
		model, next := h.Update(cmd())
		h, cmd = model.(Model), next
	}
	assertDrawn(t, h, "refunds in Title epic", "epic", "  schema", "  tax", "lone")
	if h.SelectedSessionID() != "schema" {
		t.Fatalf("selected %q, want schema", h.SelectedSessionID())
	}
	if len(stub.reqs) == 0 || stub.reqs[0].GetId() != "schema" {
		t.Fatalf("requests %v", stub.reqs)
	}
}

func TestMoveAtTheEdgeOfAParentDoesNothing(t *testing.T) {
	h := selectRow(t, nestedHome(t), "tax")
	before := drawn(h)
	h, cmd := h.moveSelectedSession(pb.MoveDirection_MOVE_DIRECTION_UP)
	if cmd != nil || !slices.Equal(drawn(h), before) {
		t.Fatalf("moved the first sub-session out of its parent: %q", drawn(h))
	}
}

func TestMoveTakesAWholeFamilyPastItsNeighbour(t *testing.T) {
	sessions := []*pb.Session{
		familyMember("lone"), familyMember("epic"), familyMember("child", under("epic")),
	}
	for _, tt := range []struct {
		name, id  string
		direction pb.MoveDirection
		want      []string
	}{
		{"row down past a family", "lone", pb.MoveDirection_MOVE_DIRECTION_DOWN, []string{"epic", "  child", "lone"}},
		{"family up", "epic", pb.MoveDirection_MOVE_DIRECTION_UP, []string{"epic", "  child", "lone"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := selectRow(t, nestedHome(t, slices.Clone(sessions)...), tt.id)
			h, _ = h.moveSelectedSession(tt.direction)
			assertDrawn(t, h, tt.want...)
			if h.SelectedSessionID() != tt.id {
				t.Fatalf("selected %q, want %s", h.SelectedSessionID(), tt.id)
			}
		})
	}
}

func TestIconsInATitleAreNotTakenForBoardLines(t *testing.T) {
	icons := "Icons \uf100 \uf101 " + string(overlayBase)
	h := nestedHome(t)
	h.Sessions[4].Title = icons
	h.BuildTableRows()

	if got := ansi.StringWidth(string(overlayBase)); got != 1 {
		t.Fatalf("marker is %d cells, want 1", got)
	}
	view := ansi.Strip(h.boardView())
	for _, want := range []string{icons, "0 of 3 merged · 1 needs you", "in Title epic"} {
		if !strings.Contains(view, want) {
			t.Fatalf("%q missing from\n%s", want, view)
		}
	}
}

func TestEveryKeyOnAParentRowWithNoSessionSendsNothing_Sessions_AC306326(t *testing.T) {
	var opened []string
	open := OpenURLFunc
	OpenURLFunc = func(url string) error { opened = append(opened, url); return nil }
	t.Cleanup(func() { OpenURLFunc = open })

	keys := []tea.KeyPressMsg{
		specialKeyPress(tea.KeyEnter), specialKeyPress(tea.KeyLeft), specialKeyPress(tea.KeyRight),
		specialKeyPress(tea.KeyUp), specialKeyPress(tea.KeyDown), specialKeyPress(tea.KeyEsc),
		specialKeyPress(tea.KeyHome), specialKeyPress(tea.KeyEnd), specialKeyPress(tea.KeyPgUp),
		specialKeyPress(tea.KeyPgDown), specialKeyPress(tea.KeySpace),
		{Code: tea.KeyUp, Mod: tea.ModAlt}, {Code: tea.KeyDown, Mod: tea.ModAlt},
	}
	for _, binding := range ui.AttentionActionBindings {
		keys = append(keys, keyPress([]rune(binding.Key)[0]))
	}
	for _, key := range "abcdefhijklnsuwyL/" {
		keys = append(keys, keyPress(key))
	}

	for _, key := range keys {
		t.Run(key.String(), func(t *testing.T) {
			h := nestedHome(t,
				familyMember("lone"),
				familyMember("part", onTicket),
				familyMember("other", onTicket),
				familyMember("after"))
			for _, e := range h.entries() {
				if e.sess == nil {
					row, ok := h.rowForKey(e.key())
					if !ok {
						t.Fatal("the parent row is not drawn")
					}
					h.moveCursor(row)
				}
			}
			if h.SelectedSession() != nil || h.SelectedParent() == "" {
				t.Fatalf("cursor is not on the parent row: %q", drawn(h))
			}

			model, cmd := h.HandleKey(key)
			// Running the command is what would send a request: the stub
			// panics on any call it does not record.
			for _, msg := range runAll(cmd) {
				if result, ok := msg.(ui.AttentionActionResultMsg); ok {
					t.Fatalf("started %v", result.Action)
				}
			}
			after := model.(Model)
			if sent := after.Client.(*moveStubClient).reqs; len(sent) != 0 || after.MoveInFlight != 0 {
				t.Fatalf("sent %v", sent)
			}
			if after.AttentionAction.Active() || after.Rename.Active() || after.LabelPicker.Active() || len(opened) != 0 {
				t.Fatalf("acted on a row with no session: opened %q", opened)
			}
		})
	}
}

// runAll runs cmd and every command a batch holds.
func runAll(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, inner := range batch {
		out = append(out, runAll(inner)...)
	}
	return out
}

func TestRepositoriesWithOneNameGroupByOrigin(t *testing.T) {
	from := func(origin string) familySession {
		return func(s *pb.Session) { s.RepoOriginUrl = origin }
	}
	h := nestedHome(t)
	h.Settings.HomeGroupBy = config.GroupByRepository
	h.Sessions = []*pb.Session{
		familyMember("first", from("git@github.com:one/web.git")),
		familyMember("second", from("https://github.com/two/web")),
		familyMember("third", from("https://github.com/One/web.git")),
	}
	h.BuildTableRows()

	assertDrawn(t, h, "first", "third", "second")
	var titles []string
	for _, e := range h.entries() {
		if e.section != "" {
			titles = append(titles, e.section)
		}
	}
	if !slices.Equal(titles, []string{"web", "web"}) {
		t.Fatalf("titles = %q", titles)
	}
}
