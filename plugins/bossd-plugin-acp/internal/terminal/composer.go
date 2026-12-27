package terminal

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// composer is the text being typed.
type composer struct {
	text []rune
	at   int
}

func (c *composer) String() string { return string(c.text) }

func (c *composer) clear() { c.text, c.at = nil, 0 }

func (c *composer) insert(s string) {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", "    ").Replace(s)
	c.text = slices.Insert(c.text, c.at, []rune(s)...)
	c.at += len([]rune(s))
}

// edit applies an editing key and reports whether it was one.
func (c *composer) edit(key string) bool {
	switch key {
	case "left", "ctrl+b":
		c.at = max(0, c.at-1)
	case "right", "ctrl+f":
		c.at = min(len(c.text), c.at+1)
	case "home", "ctrl+a":
		c.at = c.lineStart()
	case "end", "ctrl+e":
		c.at = c.lineEnd()
	case "backspace", "ctrl+h":
		c.remove(max(0, c.at-1), c.at)
	case "delete":
		c.remove(c.at, min(len(c.text), c.at+1))
	case "ctrl+w", "alt+backspace":
		c.remove(c.wordStart(), c.at)
	case "ctrl+k":
		c.remove(c.at, c.lineEnd())
	case "ctrl+u":
		c.clear()
	default:
		return false
	}
	return true
}

func (c *composer) remove(from, to int) {
	c.text = slices.Delete(c.text, from, to)
	c.at = from
}

func (c *composer) lineStart() int {
	for i := c.at; i > 0; i-- {
		if c.text[i-1] == '\n' {
			return i
		}
	}
	return 0
}

func (c *composer) lineEnd() int {
	if i := slices.Index(c.text[c.at:], '\n'); i >= 0 {
		return c.at + i
	}
	return len(c.text)
}

func (c *composer) wordStart() int {
	i := c.at
	for i > 0 && c.text[i-1] == ' ' {
		i--
	}
	for i > 0 && c.text[i-1] != ' ' && c.text[i-1] != '\n' {
		i--
	}
	return i
}

// rows wraps the text to width and finds the cursor in it.
func (c *composer) rows(width int) (rows []string, x, y int) {
	var row strings.Builder
	used := 0
	next := func() {
		rows = append(rows, row.String())
		row.Reset()
		used = 0
	}
	for i := 0; i <= len(c.text); i++ {
		w := 0
		if i < len(c.text) && c.text[i] != '\n' {
			w = ansi.StringWidth(string(c.text[i]))
		}
		if used+w > width || (used == width && i == c.at) {
			next()
		}
		if i == c.at {
			x, y = used, len(rows)
		}
		if i == len(c.text) {
			break
		}
		if c.text[i] == '\n' {
			next()
			continue
		}
		row.WriteRune(c.text[i])
		used += w
	}
	next()
	return rows, x, y
}
