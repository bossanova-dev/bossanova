// Package samecode finds the function two running sessions both change, so they
// can be put on top of each other before their pull requests conflict.
package samecode

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Function is a function of a file as it was before a session changed it.
type Function struct {
	File string
	Name string
	// header is its first line. Two versions of a file have the same function
	// when they have the same header.
	header string
	// lines is how long it is, and changed where in it the change is, from its
	// first line.
	lines   int
	changed []Span
}

// Work is what a session has done so far.
type Work struct {
	// Functions are the existing ones it changes; not those it adds.
	Functions   []Function
	CommittedAt time.Time
}

const (
	// longFunction is the length from which a function holds more than one
	// thing: a whole screen, a table of cases.
	longFunction = 60
	// nearLines is how far apart two changes to a long function may be and
	// still be about the same thing in it.
	nearLines = 10
)

// Span is a run of lines of the old file, from 1. An insertion has none: it
// comes after line Start, and Count is 0.
type Span struct{ Start, Count int }

// headers recognise the first line of a function, by file extension. A language
// that is not here is not compared: data and prose have no functions, and a
// guess would warn about nothing.
var headers = func() map[string][]*regexp.Regexp {
	script := compile(
		`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*(\w+)`,
		`^\s*(?:export\s+)?(?:const|let|var)\s+(\w+)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^=]*$|(?:\([^)]*\)|\w+)[^=]*=>)`,
		`^\s+(?:(?:public|private|protected|static|async|override|get|set)\s+|[#*])*(\w+)\s*(?:<[^>]*>)?\([^;]*\{\s*$`,
	)
	curly := compile(
		`^\s*(?:[\w<>\[\],.?&*:@]+\s+)+[*&]*(?:\w+::)*(\w+)\s*\([^;=]*(?:\{\s*)?$`,
	)
	byLanguage := map[string][]*regexp.Regexp{
		".go":             compile(`^func\s+(?:\([^)]*\)\s*)?(\w+)`),
		".py":             compile(`^\s*(?:async\s+)?def\s+(\w+)`),
		".rb":             compile(`^\s*def\s+(?:self\.)?(\w+[?!=]?)`),
		".rs":             compile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:(?:const|async|unsafe|extern(?:\s+"[^"]*")?)\s+)*fn\s+(\w+)`),
		".php":            compile(`^\s*(?:\w+\s+)*function\s+&?(\w+)`),
		".swift":          compile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:[\w()]+\s+)*func\s+(\w+)`, `^\s*(?:[\w()]+\s+)*var\s+(\w+)\s*:[^=]*\{\s*$`),
		".kt .kts":        compile(`^\s*(?:\w+\s+)*fun\s+(?:<[^>]*>\s*)?(?:[\w<>?]+\.)?(\w+)`),
		".ex .exs":        compile(`^\s*defp?\s+(\w+[?!]?)`),
		".sh .bash":       compile(`^\s*(?:function\s+)?([\w-]+)\s*\(\)`),
		".js .jsx .mjs":   script,
		".cjs .ts .tsx":   script,
		".vue .svelte":    script,
		".java .cs .dart": curly,
		".c .h .cc .cpp":  curly,
		".hpp .m .mm":     curly,
	}
	out := make(map[string][]*regexp.Regexp)
	for exts, patterns := range byLanguage {
		for ext := range strings.FieldsSeq(exts) {
			out[ext] = patterns
		}
	}
	return out
}()

// keywords open a block the way a method does.
var keywords = []string{"if", "for", "while", "switch", "catch", "return", "else", "function", "with", "do", "new", "synchronized", "using", "lock", "super"}

func compile(patterns ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = regexp.MustCompile(p)
	}
	return out
}

// CanCompare reports whether file is in a language whose functions are known.
func CanCompare(file string) bool { return headers[strings.ToLower(path.Ext(file))] != nil }

// generated marks a file that a tool writes. Two sessions that both ran the
// tool did not work on the same thing, and running it again settles it.
var generated = regexp.MustCompile(`(?i)do not edit|@generated|auto-?generated`)

// isGenerated reads the comment at the top of a file.
func isGenerated(content string) bool {
	return generated.MatchString(content[:min(len(content), 600)])
}

// Changed returns the functions of file that spans touch, each once: the
// innermost one around each span. content is the file the spans count in.
func Changed(file, content string, spans []Span) []Function {
	if isGenerated(content) {
		return nil
	}
	lines := strings.Split(content, "\n")
	blocks := functions(file, lines)
	var out []Function
	for _, span := range spans {
		at := innermost(blocks, span)
		if at < 0 {
			continue
		}
		b := blocks[at]
		in := Span{Start: span.Start - b.first, Count: span.Count}
		f := Function{File: file, Name: b.name, header: strings.TrimSpace(lines[b.first-1]), lines: b.last - b.first + 1, changed: []Span{in}}
		if i := slices.IndexFunc(out, f.isSame); i >= 0 {
			out[i].changed = append(out[i].changed, in)
		} else {
			out = append(out, f)
		}
	}
	return out
}

func (f Function) isSame(g Function) bool { return f.File == g.File && f.header == g.header }

// block is a function's lines, first and last included, from 1.
type block struct {
	name        string
	first, last int
}

// innermost returns the index of the last block to start that span touches, or
// -1. Something added right after a function's last line is not in it.
func innermost(blocks []block, span Span) int {
	for i, b := range slices.Backward(blocks) {
		if span.Count == 0 && span.Start >= b.first && span.Start < b.last {
			return i
		}
		if span.Count > 0 && span.Start <= b.last && span.Start+span.Count > b.first {
			return i
		}
	}
	return -1
}

// functions lists the functions of a file by where they start.
func functions(file string, lines []string) []block {
	var out []block
	for i, line := range lines {
		if name := functionName(file, line); name != "" {
			out = append(out, block{name: name, first: i + 1, last: lastLine(lines, i) + 1})
		}
	}
	return out
}

func functionName(file, line string) string {
	for _, pattern := range headers[strings.ToLower(path.Ext(file))] {
		if m := pattern.FindStringSubmatch(line); m != nil && !slices.Contains(keywords, m[1]) && !startsWithKeyword(line) {
			return m[1]
		}
	}
	return ""
}

func startsWithKeyword(line string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return slices.Contains([]string{"return", "else", "new", "throw", "await", "}"}, word)
}

// lastLine finds where the function that starts at line first ends, by
// indentation: at the line that closes it, or before the next one that is
// indented no deeper. Lines count from 0.
func lastLine(lines []string, first int) int {
	depth := indent(lines[first])
	last := first
	for i := first + 1; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		if text == "" {
			continue
		}
		if indent(lines[i]) > depth {
			last = i
			continue
		}
		if !strings.ContainsAny(text[:1], ")]}{") && text != "end" {
			return last
		}
		last = i
		// ") error {" goes on; "}" and "end" do not.
		if !strings.HasSuffix(text, "{") && !strings.HasSuffix(text, "(") && !strings.HasSuffix(text, ":") {
			return last
		}
	}
	return last
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// Shared returns a function that a and b both change the same part of, or
// false.
func Shared(a, b []Function) (Function, bool) {
	for _, f := range a {
		for _, g := range b {
			if f.isSame(g) && (max(f.lines, g.lines) < longFunction || areNear(f.changed, g.changed)) {
				return f, true
			}
		}
	}
	return Function{}, false
}

func areNear(a, b []Span) bool {
	for _, s := range a {
		for _, t := range b {
			if s.Start <= t.Start+t.Count+nearLines && t.Start <= s.Start+s.Count+nearLines {
				return true
			}
		}
	}
	return false
}
