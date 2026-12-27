package client

import (
	"encoding/json"
	"slices"
	"testing"

	acp "github.com/coder/acp-go-sdk"

	"github.com/recurser/bossd-plugin-acp/internal/state"
)

func readForm(t *testing.T, params string) []field {
	t.Helper()
	var req acp.CreateElicitationRequest
	if err := json.Unmarshal([]byte(params), &req); err != nil {
		t.Fatal(err)
	}
	fields, ok := formFields(req.Form, propertyOrder([]byte(`{"params":`+params+`}`)))
	if !ok {
		t.Fatal("form not read")
	}
	return fields
}

// Claude puts the question in the form's message and a heading in the field.
func TestClaudesQuestion(t *testing.T) {
	fields := readForm(t, `{"mode":"form","sessionId":"s","message":"Which sizes would you like?","requestedSchema":{"type":"object","properties":{"question_0":{"type":"array","title":"Sizes","items":{"anyOf":[{"const":"Small","title":"Small","description":"Include small"},{"const":"Large","title":"Large"}]}},"question_0_custom":{"type":"string","title":"Other","description":"Type your own answer."}}}}`)
	if len(fields) != 1 {
		t.Fatalf("fields = %v", fields)
	}
	q := fields[0].question
	if q.Title != "Sizes" || q.Text != "Which sizes would you like?" || !q.IsMultiSelect || !q.HasFreeText || !slices.Equal(q.Options, []string{"Small: Include small", "Large"}) {
		t.Errorf("question = %+v", q)
	}
	content := map[string]acp.ElicitationContentValue{}
	if err := fields[0].put(content, state.Answer{Options: []int{1}, Text: "huge"}); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(content)
	if err != nil || string(got) != `{"question_0":["Large"],"question_0_custom":"huge"}` {
		t.Errorf("content = %s, %v", got, err)
	}
}

// Codex puts each question in its field's title.
func TestCodexsQuestions(t *testing.T) {
	fields := readForm(t, `{"mode":"form","sessionId":"s","message":"Which colour? (+1 more)","requestedSchema":{"type":"object","properties":{"question_0":{"title":"Which colour?","type":"string","oneOf":[{"const":"Red","title":"Red"}]},"question_0_note":{"type":"string","title":"Additional answer or note"},"question_1":{"title":"Which toppings?","type":"string"}}}}`)
	if len(fields) != 2 {
		t.Fatalf("fields = %v", fields)
	}
	first, second := fields[0].question, fields[1].question
	if first.Text != "Which colour?" || !first.HasFreeText || len(first.Tabs) != 2 || first.IsLast() {
		t.Errorf("first = %+v", first)
	}
	if second.Text != "Which toppings?" || len(second.Options) != 0 || !second.HasFreeText || !second.IsLast() {
		t.Errorf("second = %+v", second)
	}
}
