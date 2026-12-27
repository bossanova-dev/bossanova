package state

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The kinds of prompt an agent waits on.
const (
	KindQuestion   = "question"
	KindPermission = "permission"
	KindPlan       = "plan"
)

// Question is one prompt the chat waits on, as the person sees it.
type Question struct {
	Kind          string   `json:"kind"`
	Title         string   `json:"title,omitempty"`
	Text          string   `json:"text"`
	Detail        string   `json:"detail,omitempty"`
	Options       []string `json:"options,omitempty"`
	IsMultiSelect bool     `json:"is_multi_select,omitempty"`
	HasFreeText   bool     `json:"has_free_text,omitempty"`
	Selected      []int    `json:"selected,omitempty"`
	// Tabs are the questions asked together, of which this is number Active.
	Tabs   []string `json:"tabs,omitempty"`
	Active int      `json:"active,omitempty"`
}

// IsLast reports whether answering q finishes what the agent asked.
func (q Question) IsLast() bool { return q.Active >= len(q.Tabs)-1 }

// Answer is what the person chose: option indexes from zero, typed words, or
// both.
type Answer struct {
	Options []int
	Text    string
}

// ErrAnswer is why an answer does not fit its question.
type ErrAnswer string

func (e ErrAnswer) Error() string { return string(e) }

// Check reports whether a can answer q.
func (q Question) Check(a Answer) error {
	for _, i := range a.Options {
		if i < 0 || i >= len(q.Options) {
			return ErrAnswer("That option is not on the list.")
		}
	}
	switch {
	case a.Text != "" && !q.HasFreeText:
		return ErrAnswer("This question takes only the listed options.")
	case len(a.Options) > 1 && !q.IsMultiSelect:
		return ErrAnswer("This question takes one option.")
	case len(a.Options) == 0 && a.Text == "" && !q.IsMultiSelect:
		return ErrAnswer("Choose an option first.")
	}
	return nil
}

// Line writes a as the line that answers the question named by code:
//
//	#k3x9ab=1,3;typed words
//
// The code makes the answer good for that question only: typed anywhere else
// it does nothing.
func (a Answer) Line(code string) string {
	numbers := make([]string, len(a.Options))
	for i, option := range a.Options {
		numbers[i] = strconv.Itoa(option + 1)
	}
	line := fmt.Sprintf("#%s=%s", code, strings.Join(numbers, ","))
	if a.Text != "" {
		line += ";" + a.Text
	}
	return line
}

// ParseAnswer reads an answer line. ok is false for any other text.
func ParseAnswer(line string) (code string, a Answer, ok bool) {
	rest, isAnswer := strings.CutPrefix(strings.TrimSpace(line), "#")
	code, rest, hasBody := strings.Cut(rest, "=")
	if !isAnswer || !hasBody || !codePattern.MatchString(code) {
		return "", Answer{}, false
	}
	numbers, text, _ := strings.Cut(rest, ";")
	for _, number := range strings.Split(numbers, ",") {
		if number == "" {
			continue
		}
		n, err := strconv.Atoi(number)
		if err != nil {
			return "", Answer{}, false
		}
		if !slices.Contains(a.Options, n-1) {
			a.Options = append(a.Options, n-1)
		}
	}
	a.Text = text
	return code, a, true
}
