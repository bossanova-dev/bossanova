// Package plainmd turns an agent's markdown message into the plain words a summary shows.
package plainmd

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	sentenceClosers   = `"'”’)]」』）`
	questionMarks     = "?？"
	codeSpanCharStart = 0xE000
)

var (
	markdownRule        = regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`)
	markdownBlockMarker = regexp.MustCompile(`^\s*(?:(?:#{1,6}|>|[-*+])(?:\s+|$))+`)
	markdownNumbered    = regexp.MustCompile(`^\s*\d+[.)]\s`)
	markdownFence       = regexp.MustCompile("^\\s*(`{3,}|~{3,})")
	markdownTableRule   = regexp.MustCompile(`^\s*\|?(?:\s*:?-+:?\s*\|)+\s*:?-*:?\s*$`)
	// markdownHeadingCloser is a heading's closing hashes and any quotes or
	// brackets after them.
	markdownHeadingCloser = regexp.MustCompile(`\s+#+(["'”’)\]」』）]*)\s*$`)
	// markdownEmphasis pairs, longest delimiter first so "***x***" is one pair.
	markdownEmphasis = []*regexp.Regexp{
		regexp.MustCompile(`\*\*\*(\S(?:.*?\S)?)\*\*\*`),
		regexp.MustCompile(`\*\*(\S(?:.*?\S)?)\*\*`),
		regexp.MustCompile(`__(\S(?:.*?\S)?)__`),
		regexp.MustCompile(`\*([^\s*](?:[^*]*?[^\s*])?)\*`),
	}
)

// Paragraph is one blank-line-separated paragraph of a markdown message
// as plain words.
type Paragraph struct {
	Text string
	Kind Kind
	// Code is where each inline code span sits in Text, in order.
	Code []ByteRange
}

// Kind is what a paragraph was written as.
type Kind int

const (
	// Prose is running text.
	Prose Kind = iota
	// List opens with a bullet or a number.
	List
	// Table is a table, one bullet per row.
	Table
	// Heading is a heading that ends in a question mark.
	Heading
)

// ByteRange is text[From:To].
type ByteRange struct{ From, To int }

// Words is an agent's markdown message as one run of plain words.
func Words(text string) string {
	paragraphs := Paragraphs(text)
	texts := make([]string, 0, len(paragraphs))
	for _, p := range paragraphs {
		texts = append(texts, p.Text)
	}
	return strings.Join(texts, " ")
}

// Paragraphs is an agent's markdown message as plain words for a
// summary. Quote markers, rules and fenced code go, and an unclosed fence
// drops only its own line; headings go too unless they are all the message
// has or ask a question; bullets become "•", numbered items keep their numbers
// and a table's rows read as bullets of their cells; emphasis loses its
// asterisks and underscores and code its backticks, while the text inside
// backticks and a word such as __init__.py stay as written.
func Paragraphs(text string) []Paragraph {
	var r reader
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if fence := markdownFence.FindStringSubmatch(line); fence != nil {
			if end := closingFence(lines[i+1:], fence[1]); end >= 0 {
				i += end + 1
			}
			r.flush()
			continue
		}
		if !markdownRule.MatchString(line) && !markdownTableRule.MatchString(line) {
			r.read(line)
		}
	}
	r.flush()
	if len(r.paragraphs) > 0 {
		return r.paragraphs
	}
	r.words, r.kind = r.headings, Prose
	if len(r.words) == 0 {
		r.words = unmarkedWords(lines)
	}
	r.flush()
	return r.paragraphs
}

// reader gathers a message's paragraphs a line at a time. words is the
// paragraph being read and headings the words of every heading so far.
type reader struct {
	paragraphs      []Paragraph
	headings, words []string
	kind            Kind
}

func (r *reader) flush() {
	if plain, code := plainInline(strings.Join(r.words, " ")); plain != "" {
		r.paragraphs = append(r.paragraphs, Paragraph{plain, r.kind, code})
	}
	r.words = nil
}

// read takes a line that is neither a fence nor a rule.
func (r *reader) read(line string) {
	if strings.TrimSpace(line) == "" {
		r.flush()
		return
	}
	if cells, ok := tableCells(line); ok {
		if len(r.words) == 0 {
			r.kind = Table
		}
		r.words = append(r.words, "•", strings.Join(cells, ", "))
		return
	}
	marker := markdownBlockMarker.FindString(line)
	if strings.Contains(marker, "#") {
		r.readHeading(line[len(marker):])
		return
	}
	bullet := strings.ContainsAny(marker, "-*+")
	if len(r.words) == 0 {
		r.kind = Prose
		if bullet || markdownNumbered.MatchString(line) {
			r.kind = List
		}
	}
	if bullet {
		r.words = append(r.words, "•")
	}
	r.words = append(r.words, strings.Fields(line[len(marker):])...)
}

func (r *reader) readHeading(text string) {
	heading := strings.Fields(markdownHeadingCloser.ReplaceAllString(text, "$1"))
	r.headings = append(r.headings, heading...)
	if len(heading) == 0 {
		return
	}
	if last := strings.TrimRight(heading[len(heading)-1], sentenceClosers); strings.ContainsAny(lastRune(last), questionMarks) {
		r.flush()
		r.words, r.kind = heading, Heading
		r.flush()
	}
}

// unmarkedWords is every word outside a fence line or a rule.
func unmarkedWords(lines []string) []string {
	var words []string
	for _, line := range lines {
		if !markdownFence.MatchString(line) && !markdownRule.MatchString(line) {
			words = append(words, strings.Fields(line)...)
		}
	}
	return words
}

// closingFence is the index in lines of the fence that closes one opened with
// open, or -1 when the message never closes it.
func closingFence(lines []string, open string) int {
	for i, line := range lines {
		if fence := markdownFence.FindStringSubmatch(line); fence != nil && fence[1][0] == open[0] && len(fence[1]) >= len(open) {
			return i
		}
	}
	return -1
}

// tableCells is a markdown table row's non-empty cells.
func tableCells(line string) ([]string, bool) {
	row := strings.TrimSpace(line)
	if !strings.HasPrefix(row, "|") {
		return nil, false
	}
	var cells []string
	for _, cell := range strings.Split(strings.Trim(row, "|"), "|") {
		if cell = strings.TrimSpace(cell); cell != "" {
			cells = append(cells, cell)
		}
	}
	return cells, true
}

// plainInline drops emphasis's asterisks and underscores and code's
// backticks, leaving the text inside backticks as written and a space where
// the backticks held one, and collapses runs of spaces. An emphasis pair
// counts only outside a word, so __init__.py and *.go stay; a stray "**"
// goes. code is where each code span sits in the text.
func plainInline(text string) (string, []ByteRange) {
	spans := strings.Split(text, "`")
	var code []codeSpan
	var b strings.Builder
	for i, span := range spans {
		if i%2 == 1 && i != len(spans)-1 {
			words := strings.Join(strings.Fields(span), " ")
			if words == "" {
				if span != "" {
					b.WriteByte(' ')
				}
				continue
			}
			b.WriteRune(rune(codeSpanCharStart + len(code)))
			code = append(code, codeSpan{words, strings.HasPrefix(span, " "), strings.HasSuffix(span, " ")})
			continue
		}
		b.WriteString(span)
	}
	plain := b.String()
	for _, pair := range markdownEmphasis {
		plain = replaceEmphasis(plain, pair)
	}
	return expandCodeSpans(strings.Join(strings.Fields(strings.ReplaceAll(plain, "**", "")), " "), code)
}

// codeSpan is an inline code span's words, and whether a space stood inside
// its opening or closing backtick.
type codeSpan struct {
	words       string
	lead, trail bool
}

// expandCodeSpans puts each code span back where its placeholder rune stands,
// with a space for the padding inside its backticks unless one is there
// already, and says where each now sits. The padding stays out of the text
// until now so emphasis around the backticks still pairs.
func expandCodeSpans(text string, code []codeSpan) (string, []ByteRange) {
	if len(code) == 0 {
		return text, nil
	}
	var b strings.Builder
	var at []ByteRange
	pad := false
	for _, r := range text {
		if pad && r != ' ' {
			b.WriteByte(' ')
		}
		pad = false
		if i := int(r) - codeSpanCharStart; i >= 0 && i < len(code) {
			if s := b.String(); code[i].lead && s != "" && !strings.HasSuffix(s, " ") {
				b.WriteByte(' ')
			}
			at = append(at, ByteRange{b.Len(), b.Len() + len(code[i].words)})
			b.WriteString(code[i].words)
			pad = code[i].trail
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), at
}

// replaceEmphasis drops the delimiters of each pair that sits outside a word:
// nothing word-like before it, and after it only the end, a space, or
// punctuation that is itself followed by the end or a space.
func replaceEmphasis(text string, pair *regexp.Regexp) string {
	var b strings.Builder
	last := 0
	for _, m := range pair.FindAllStringSubmatchIndex(text, -1) {
		if !emphasisBoundary(text[:m[0]], text[m[1]:]) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(text[m[2]:m[3]])
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String()
}

func emphasisBoundary(before, after string) bool {
	if r, _ := utf8.DecodeLastRuneInString(before); before != "" && isWordRune(r) {
		return false
	}
	rest := strings.TrimLeftFunc(after, unicode.IsPunct)
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsSpace(r) || (rest == after && !isWordRune(r))
}

func lastRune(text string) string {
	_, size := utf8.DecodeLastRuneInString(text)
	return text[len(text)-size:]
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || unicode.Is(unicode.Co, r)
}
