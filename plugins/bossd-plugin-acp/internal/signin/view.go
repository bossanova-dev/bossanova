package signin

import (
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// View is what a sign-in program shows, without its decoration.
type View struct {
	lines []string
	// Link is the page to open, and Code what that page asks for.
	Link, Code string
	// Options are the choices of a menu, of which the one at is highlighted.
	Options []string
	at      int
	// heading is the line above the menu.
	heading string
	// field is the line of the first box to type in, or -1.
	field int
}

var (
	linkPattern = regexp.MustCompile(`https?://[^\s"'<>│|]+`)
	// smallPrint is a link to read, not a page to sign in on.
	smallPrint  = regexp.MustCompile(`(?i)\b(?:terms|tos|privacy|docs)\b`)
	codePattern = regexp.MustCompile(`\b[A-Z0-9]{3,6}-[A-Z0-9]{3,6}\b`)
	// A highlighted row starts with one of these, and in some menus the others
	// start with a hollow mark.
	markedRow = regexp.MustCompile(`^(\s*[❯›▸▶➤→●◉>]\s+)(\S.*)$`)
	otherRow  = regexp.MustCompile(`^(\s*[○◯]?\s+)(\S.*)$`)
	fieldRow  = regexp.MustCompile(`^\s*[❯›>] [^○◯☐\[]`)
	// tickRow is an option to turn on or off, which Enter does not pick.
	tickRow = regexp.MustCompile(`^(?:[○◯☐☑◉]|\[.?\])`)
	// elapsed is a clock or a countdown, which ticks without asking anything new.
	elapsed = regexp.MustCompile(`\d+:\d\d|\d+ ?(?:s|sec|seconds|m|min|minutes)\b`)
)

func read(screen string) View {
	v := View{at: -1, field: -1}
	for _, line := range strings.Split(screen, "\n") {
		v.lines = append(v.lines, strings.TrimRight(strings.Map(plain, line), " "))
	}
	text := strings.Join(v.lines, "\n")
	for _, link := range linkPattern.FindAllString(text, -1) {
		if !smallPrint.MatchString(link) {
			v.Link = strings.TrimRight(link, ".,;)")
		}
	}
	v.Code = codePattern.FindString(linkPattern.ReplaceAllString(text, ""))
	v.readMenu()
	if len(v.Options) == 0 {
		// Beside a link to open, such a row only says how the sign-in goes.
		v.field = slices.IndexFunc(v.lines, func(line string) bool {
			return fieldRow.MatchString(line) && (v.Link == "" || strings.Contains(line, v.Link))
		})
	}
	return v
}

// plain turns the characters that draw boxes, logos and spinners into spaces.
func plain(r rune) rune {
	switch {
	case r >= 0x2500 && r <= 0x259f, r >= 0x2800 && r <= 0x28ff, r == 0:
		return ' '
	case r != '\n' && unicode.IsControl(r):
		return -1
	}
	return r
}

// readMenu finds the highlighted row and the rows in line with it.
func (v *View) readMenu() {
	marked := -1
	for i, line := range v.lines {
		if m := markedRow.FindStringSubmatch(line); m != nil && !strings.HasPrefix(m[2], "http") {
			marked = i
		}
	}
	if marked < 0 {
		return
	}
	column := len([]rune(markedRow.FindStringSubmatch(v.lines[marked])[1]))
	option := func(i int) string {
		m := otherRow.FindStringSubmatch(v.lines[i])
		if i == marked {
			m = markedRow.FindStringSubmatch(v.lines[i])
		}
		if m == nil || len([]rune(m[1])) != column {
			return ""
		}
		return strings.Join(strings.Fields(m[2]), " ")
	}
	first, last := marked, marked
	for first > 0 && (option(first-1) != "" || v.lines[first-1] == "" && first > 1 && option(first-2) != "") {
		first--
	}
	for last < len(v.lines)-1 && (option(last+1) != "" || v.lines[last+1] == "" && last < len(v.lines)-2 && option(last+2) != "") {
		last++
	}
	// Where blank lines part the options, the lines below each explain it.
	isParted := slices.Contains(v.lines[first:last+1], "")
	for i := first; i <= last; i++ {
		name := option(i)
		if name == "" || isParted && i > first && v.lines[i-1] != "" {
			continue
		}
		if i == marked {
			v.at = len(v.Options)
		}
		v.Options = append(v.Options, name)
	}
	if v.at < 0 || len(v.Options) < 2 || slices.ContainsFunc(v.Options, tickRow.MatchString) {
		v.Options, v.at = nil, -1
		return
	}
	v.heading = headingAbove(v.lines[:first])
}

func headingAbove(lines []string) string {
	for _, line := range slices.Backward(lines) {
		line = strings.TrimSpace(line)
		if strings.IndexFunc(line, unicode.IsLetter) >= 0 && !strings.HasPrefix(line, "Search") {
			return strings.TrimLeftFunc(line, func(r rune) bool { return unicode.IsSymbol(r) || unicode.IsSpace(r) })
		}
	}
	return ""
}

// Highlighted is the menu's current option.
func (v View) Highlighted() string {
	if v.at < 0 {
		return ""
	}
	return v.Options[v.at]
}

// Heading is what the menu asks.
func (v View) Heading() string { return v.heading }

// Last is the final line that says something.
func (v View) Last() string {
	for _, line := range slices.Backward(v.lines) {
		if words := strings.TrimSpace(line); strings.IndexFunc(words, unicode.IsLetter) >= 0 {
			return words
		}
	}
	return ""
}

// Prompt is the final line when it asks for something to be typed.
func (v View) Prompt() string {
	if last := strings.TrimRight(v.Last(), " _"); strings.HasSuffix(last, ":") || strings.HasSuffix(last, "?") {
		return last
	}
	return ""
}

// Words are the last few lines, for a screen that is neither a menu nor a link.
func (v View) Words(count int) string { return words(v.lines, count) }

// Field is what a screen with a box to type in says above the box, and what
// stands in the box.
func (v View) Field() (asks, holds string) {
	if v.field < 0 {
		return "", ""
	}
	return words(v.lines[:v.field], 2), strings.TrimLeft(v.lines[v.field], " ❯›>")
}

func words(lines []string, count int) string {
	var said []string
	for _, line := range slices.Backward(lines) {
		line = strings.Join(strings.Fields(line), " ")
		isWords := strings.IndexFunc(line, unicode.IsLetter) >= 0 && !strings.ContainsAny(line[:1], `{}[]"`)
		if isWords && len(said) < count {
			said = append(said, line)
		}
	}
	slices.Reverse(said)
	return strings.Join(said, "\n")
}

func (v View) isEmpty() bool { return v.Last() == "" }

// Same reports whether v asks for what o asks for. Moving through a menu, a
// spinner and a clock change nothing.
func (v View) Same(o View) bool {
	if v.Link != o.Link || v.Code != o.Code || !slices.Equal(v.Options, o.Options) {
		return false
	}
	return len(v.Options) > 0 || elapsed.ReplaceAllString(v.Words(3), "") == elapsed.ReplaceAllString(o.Words(3), "")
}

// ReturnsHere reports whether the sign-in ends on a page of this computer.
func (v View) ReturnsHere() bool { return v.returnAddress() != nil }

func (v View) returnAddress() *url.URL {
	link, err := url.Parse(v.Link)
	if err != nil {
		return nil
	}
	back, err := url.Parse(link.Query().Get("redirect_uri"))
	if err != nil || back.Scheme != "http" || back.Port() == "" {
		return nil
	}
	if ip := net.ParseIP(back.Hostname()); back.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil
	}
	return back
}
