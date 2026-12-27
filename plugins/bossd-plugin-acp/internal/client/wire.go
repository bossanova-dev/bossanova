package client

import (
	"bufio"
	"bytes"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// messageReader passes the agent's messages on, one per line. It drops the
// lines that are not messages, because some agents print a banner or a warning
// to the same stream.
type messageReader struct {
	from  io.Reader
	forms *formOrders

	lines *bufio.Reader
	rest  []byte
}

func (r *messageReader) Read(p []byte) (int, error) {
	if r.lines == nil {
		r.lines = bufio.NewReader(r.from)
	}
	for len(r.rest) == 0 {
		line, err := r.lines.ReadBytes('\n')
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			r.forms.note(line)
			r.rest = line
			break
		}
		if err != nil {
			return 0, err
		}
	}
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	return n, nil
}

// formOrders remembers the order the fields of recent forms were written in.
type formOrders struct {
	mu     sync.Mutex
	orders map[string][]string
}

func (f *formOrders) note(message []byte) {
	if !bytes.Contains(message, []byte(`"elicitation/create"`)) {
		return
	}
	order := propertyOrder(message)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.orders == nil {
		f.orders = map[string][]string{}
	}
	f.orders[orderKey(order)] = order
}

// of returns the order the named fields were written in, if a form had them.
func (f *formOrders) of(names []string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.orders[orderKey(names)]
}

func orderKey(names []string) string {
	sorted := slices.Sorted(slices.Values(names))
	return strings.Join(sorted, "\x00")
}

// tail keeps the end of what an agent writes to its error stream.
type tail struct {
	mu   sync.Mutex
	data []byte
}

const tailBytes = 4096

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - tailBytes; extra > 0 {
		t.data = append([]byte(nil), t.data[extra:]...)
	}
	return len(p), nil
}

// reason is the line that says why the agent stopped: what npm reports when it
// was npm that failed, and otherwise the final line.
func (t *tail) reason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.data)), "\n")
	for _, line := range lines {
		if m := npmReason.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			return clip(m[1])
		}
	}
	return clip(strings.TrimSpace(lines[len(lines)-1]))
}

// npm puts the reason after its codes and before its advice, and ends with the
// path of a log.
var npmReason = regexp.MustCompile(`^npm (?:error|ERR!) (?:(?:notarget|404|network|enoent) +)?([A-Z].* .*|request to .*)$`)
