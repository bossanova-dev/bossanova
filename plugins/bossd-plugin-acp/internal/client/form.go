package client

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

// field is one question of a form.
type field struct {
	name     string
	question state.Question
	// values are what the options stand for, in their order.
	values []string
	// note is the plain text field beside a choice that takes the person's own
	// words, or "".
	note string
	kind fieldKind
}

type fieldKind int

const (
	fieldText fieldKind = iota
	fieldChoice
	fieldChoices
	fieldBool
	fieldInteger
	fieldNumber
)

// formFields turns a form into the questions to ask, one per field. It reports
// false for a field this client cannot show.
//
// Agents send each question as a choice with a plain text field beside it for
// the person's own answer (question_0 with question_0_custom from Claude, or
// question_0_note from Codex). Those two are one question here.
func formFields(form *acp.CreateElicitationForm, order []string) ([]field, bool) {
	schema := form.RequestedSchema
	names := orderedNames(schema.Properties, order)
	var fields []field
	for _, name := range names {
		if i := choiceBefore(fields, name); i >= 0 && isPlainText(schema.Properties[name]) {
			fields[i].note, fields[i].question.HasFreeText = name, true
			continue
		}
		f, ok := newField(name, schema.Properties[name])
		if !ok {
			return nil, false
		}
		fields = append(fields, f)
	}
	for i := range fields {
		q := &fields[i].question
		if len(fields) == 1 {
			addMessage(q, form.Message, names)
		} else {
			q.Active = i
			for _, f := range fields {
				q.Tabs = append(q.Tabs, firstNonEmpty(f.question.Title, "Question "+strconv.Itoa(len(q.Tabs)+1)))
			}
		}
	}
	return fields, true
}

// addMessage puts a form's own message to its only question. Claude sends the
// question there and only a heading in the field; Codex repeats the field.
func addMessage(q *state.Question, message string, names []string) {
	message = strings.TrimSpace(message)
	switch {
	case message == "" || strings.Contains(message, q.Text):
	case slices.Contains(names, q.Text):
		q.Text = message
	case q.Title == "":
		q.Title, q.Text = q.Text, message
	default:
		q.Text = message + " " + q.Text
	}
}

func newField(name string, p acp.ElicitationPropertySchema) (field, bool) {
	f := field{name: name, question: state.Question{Kind: state.KindQuestion}}
	q := &f.question
	switch {
	case p.String != nil:
		q.Title, q.Text = words(p.String.Title, p.String.Description, name)
		f.setChoices(p.String.OneOf, p.String.Enum)
		f.kind = fieldChoice
		if len(f.values) == 0 {
			f.kind, q.HasFreeText = fieldText, true
		}
	case p.Array != nil:
		q.Title, q.Text = words(p.Array.Title, p.Array.Description, name)
		f.kind, q.IsMultiSelect = fieldChoices, true
		switch items := p.Array.Items; {
		case items.Titled != nil:
			f.setChoices(items.Titled.AnyOf, nil)
		case items.String != nil:
			f.setChoices(nil, items.String.Enum)
		}
		return f, len(f.values) > 0
	case p.Boolean != nil:
		q.Title, q.Text = words(p.Boolean.Title, p.Boolean.Description, name)
		f.kind, q.Options, f.values = fieldBool, []string{"Yes", "No"}, []string{"true", "false"}
	case p.Integer != nil:
		q.Title, q.Text = words(p.Integer.Title, p.Integer.Description, name)
		f.kind, q.HasFreeText = fieldInteger, true
	case p.Number != nil:
		q.Title, q.Text = words(p.Number.Title, p.Number.Description, name)
		f.kind, q.HasFreeText = fieldNumber, true
	default:
		return field{}, false
	}
	return f, true
}

// words splits a field's title and description into the question and its short
// heading. Codex puts the question itself in the title.
func words(title, description *string, name string) (heading, text string) {
	if description != nil && strings.TrimSpace(*description) != "" {
		if title != nil {
			heading = strings.TrimSpace(*title)
		}
		return heading, strings.TrimSpace(*description)
	}
	if title != nil && strings.TrimSpace(*title) != "" {
		return "", strings.TrimSpace(*title)
	}
	return "", name
}

func (f *field) setChoices(options []acp.EnumOption, enum []string) {
	for _, o := range options {
		label := firstNonEmpty(strings.TrimSpace(o.Title), o.Const)
		if o.Description != nil && strings.TrimSpace(*o.Description) != "" {
			label += ": " + strings.TrimSpace(*o.Description)
		}
		f.values = append(f.values, o.Const)
		f.question.Options = append(f.question.Options, label)
	}
	for _, value := range enum {
		f.values = append(f.values, value)
		f.question.Options = append(f.question.Options, value)
	}
}

func isPlainText(p acp.ElicitationPropertySchema) bool {
	return p.String != nil && len(p.String.OneOf) == 0 && len(p.String.Enum) == 0
}

// choiceBefore finds the choice that name is the text field of.
func choiceBefore(fields []field, name string) int {
	return slices.IndexFunc(fields, func(f field) bool {
		return f.note == "" && (f.kind == fieldChoice || f.kind == fieldChoices) && strings.HasPrefix(name, f.name+"_")
	})
}

var digits = regexp.MustCompile(`\d+`)

// orderedNames lists the fields in the order the agent wrote them, or by name
// when that is not known, counting question_10 after question_9.
func orderedNames(properties map[string]acp.ElicitationPropertySchema, order []string) []string {
	if len(order) == len(properties) {
		return order
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	padded := func(name string) string {
		return digits.ReplaceAllStringFunc(name, func(n string) string { return strings.Repeat("0", max(0, 12-len(n))) + n })
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(padded(a), padded(b)) })
	return names
}

// put writes the person's answer into the form's content. It reports what is
// wrong with an answer the field cannot hold.
func (f field) put(content map[string]acp.ElicitationContentValue, a state.Answer) error {
	picked := make([]string, 0, len(a.Options))
	for _, i := range a.Options {
		picked = append(picked, f.values[i])
	}
	if f.note != "" && a.Text != "" {
		content[f.note] = acp.NewElicitationContentValueString(a.Text)
	}
	switch f.kind {
	case fieldText:
		content[f.name] = acp.NewElicitationContentValueString(a.Text)
	case fieldChoice:
		if len(picked) > 0 {
			content[f.name] = acp.NewElicitationContentValueString(picked[0])
		}
	case fieldChoices:
		content[f.name] = acp.NewElicitationContentValueStringArray(picked...)
	case fieldBool:
		content[f.name] = acp.NewElicitationContentValueBoolean(picked[0] == "true")
	case fieldInteger:
		n, err := strconv.ParseInt(strings.TrimSpace(a.Text), 10, 64)
		if err != nil {
			return state.ErrAnswer("Type a whole number.")
		}
		content[f.name] = acp.NewElicitationContentValueInteger(n)
	case fieldNumber:
		n, err := strconv.ParseFloat(strings.TrimSpace(a.Text), 64)
		if err != nil {
			return state.ErrAnswer("Type a number.")
		}
		content[f.name] = acp.NewElicitationContentValueNumber(n)
	}
	return nil
}

// answerText is the answer in words, for the transcript.
func answerText(q state.Question, a state.Answer) string {
	var parts []string
	for _, i := range a.Options {
		label, _, _ := strings.Cut(q.Options[i], ": ")
		parts = append(parts, label)
	}
	if a.Text != "" {
		parts = append(parts, a.Text)
	}
	return strings.Join(parts, ", ")
}

// propertyOrder reads the order a form's fields were written in, which decoding
// into a map loses.
func propertyOrder(message []byte) []string {
	var m struct {
		Params struct {
			RequestedSchema struct {
				Properties json.RawMessage `json:"properties"`
			} `json:"requestedSchema"`
		} `json:"params"`
	}
	if json.Unmarshal(message, &m) != nil {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(m.Params.RequestedSchema.Properties)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var names []string
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil
		}
		if name, ok := name.(string); ok {
			names = append(names, name)
		}
		var skipped json.RawMessage
		if dec.Decode(&skipped) != nil {
			return nil
		}
	}
	return names
}
