package triggerprompt_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/recurser/bossalib/triggerprompt"
)

func minimalFields() triggerprompt.Fields {
	return triggerprompt.Fields{
		Name:           "deploy hook",
		PromptTemplate: "Deploy it.",
	}
}

func TestValidateSealedFields(t *testing.T) {
	with := func(mut func(*triggerprompt.Fields)) triggerprompt.Fields {
		f := minimalFields()
		mut(&f)
		return f
	}

	valid := []struct {
		name   string
		fields triggerprompt.Fields
	}{
		{"minimal", minimalFields()},
		{"every placeholder and skill", with(func(f *triggerprompt.Fields) {
			f.PayloadFields = []string{"pull_request.title", "labels"}
			f.SkillName = "boss-review:pr_check-2"
			f.PromptTemplate = "{{event.type}} {{event.source}} {{ event.repo }} {{event.pr_number}} {{event.branch}} " +
				"{{event.actor}} {{event.delivery_id}} {{trigger.name}} {{payload.pull_request.title}} {{payload.labels}}"
		})},
		{"max sized name and template", with(func(f *triggerprompt.Fields) {
			f.Name = strings.Repeat("é", triggerprompt.MaxNameRunes)
			f.PromptTemplate = strings.Repeat("x", triggerprompt.MaxPromptTemplateSize)
		})},
		{"gate script default timeout", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = "scripts/has-work.sh"
		})},
		{"gate script max timeout", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = "has-work"
			f.GateTimeoutSeconds = triggerprompt.MaxGateTimeoutSeconds
		})},
		{"gate dotfile dir", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = ".boss/gates/has-work.sh"
			f.GateTimeoutSeconds = 1
		})},
		{"gate name with dots", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = "scripts/..hidden/gate"
			f.GateTimeoutSeconds = 1
		})},
		{"gate max length", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = strings.Repeat("a", triggerprompt.MaxGateScriptPathLen)
		})},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := triggerprompt.ValidateSealedFields(tc.fields); err != nil {
				t.Fatalf("ValidateSealedFields() = %v, want nil", err)
			}
		})
	}

	invalid := []struct {
		name       string
		fields     triggerprompt.Fields
		field      string
		wantReason string
	}{
		{"empty name", with(func(f *triggerprompt.Fields) { f.Name = "" }), "name", "name is required"},
		{"blank name", with(func(f *triggerprompt.Fields) { f.Name = "   " }), "name", "name is required"},
		{"name too long", with(func(f *triggerprompt.Fields) { f.Name = strings.Repeat("a", triggerprompt.MaxNameRunes+1) }), "name", "must be valid text of at most 100 characters"},
		{"name invalid utf8", with(func(f *triggerprompt.Fields) { f.Name = "a\xffb" }), "name", "must be valid text of at most 100 characters"},
		{"name control char", with(func(f *triggerprompt.Fields) { f.Name = "a\nb" }), "name", "must not contain control characters"},
		{"empty template", with(func(f *triggerprompt.Fields) { f.PromptTemplate = "" }), "launch.prompt_template", "prompt template is required"},
		{"template too long", with(func(f *triggerprompt.Fields) {
			f.PromptTemplate = strings.Repeat("x", triggerprompt.MaxPromptTemplateSize+1)
		}), "launch.prompt_template", "must be at most 16384 bytes"},
		{"bad skill name", with(func(f *triggerprompt.Fields) { f.SkillName = "Boss Review" }), "launch.skill_name", "must match ^[a-z0-9][a-z0-9:_-]{0,63}$"},
		{"slash skill name", with(func(f *triggerprompt.Fields) { f.SkillName = "/boss" }), "launch.skill_name", "must match ^[a-z0-9][a-z0-9:_-]{0,63}$"},
		{"skill name too long", with(func(f *triggerprompt.Fields) { f.SkillName = strings.Repeat("a", 65) }), "launch.skill_name", "must match ^[a-z0-9][a-z0-9:_-]{0,63}$"},
		{"absolute gate path", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "/usr/local/bin/gate" }), "gate.script_path", "must be relative to the repo root, e.g. scripts/has-work.sh"},
		{"parent gate segment", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "../outside.sh" }), "gate.script_path", `must not contain a ".." segment`},
		{"inner parent gate segment", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/../../outside.sh" }), "gate.script_path", `must not contain a ".." segment`},
		{"bare parent gate", with(func(f *triggerprompt.Fields) { f.GateScriptPath = ".." }), "gate.script_path", `must not contain a ".." segment`},
		{"trailing parent gate", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/.." }), "gate.script_path", `must not contain a ".." segment`},
		{"gate space", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/has work.sh" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate arguments", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/has-work.sh --verbose" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate tab", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/has-work.sh\t" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate newline", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/a.sh\nrm" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate control char", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/a\x01.sh" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate invalid utf8", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/\xff.sh" }), "gate.script_path", "must not contain whitespace or control characters"},
		{"gate leading dot slash", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "./scripts/has-work.sh" }), "gate.script_path", "must be a clean file path, e.g. scripts/has-work.sh"},
		{"gate doubled slash", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts//has-work.sh" }), "gate.script_path", "must be a clean file path, e.g. scripts/has-work.sh"},
		{"gate trailing slash", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/" }), "gate.script_path", "must be a clean file path, e.g. scripts/has-work.sh"},
		{"gate dot", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "." }), "gate.script_path", "must be a clean file path, e.g. scripts/has-work.sh"},
		{"gate too long", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = strings.Repeat("a", triggerprompt.MaxGateScriptPathLen+1)
		}), "gate.script_path", "must be at most 512 bytes"},
		{"gate timeout above 300", with(func(f *triggerprompt.Fields) {
			f.GateScriptPath = "scripts/has-work.sh"
			f.GateTimeoutSeconds = triggerprompt.MaxGateTimeoutSeconds + 1
		}), "gate.timeout_seconds", "must be between 0 and 300"},
		{"gate negative timeout", with(func(f *triggerprompt.Fields) { f.GateScriptPath = "scripts/has-work.sh"; f.GateTimeoutSeconds = -1 }), "gate.timeout_seconds", "must be between 0 and 300"},
		{"gate timeout without script", with(func(f *triggerprompt.Fields) { f.GateTimeoutSeconds = 90 }), "gate.timeout_seconds", "requires gate.script_path"},
		{"unknown placeholder", with(func(f *triggerprompt.Fields) { f.PromptTemplate = "Go {{event.nope}}" }), "launch.prompt_template", "unknown placeholder {{event.nope}}"},
		{"undeclared payload placeholder", with(func(f *triggerprompt.Fields) {
			f.PayloadFields = []string{"body.a"}
			f.PromptTemplate = "Go {{payload.body.b}}"
		}), "launch.prompt_template", "unknown placeholder {{payload.body.b}}"},
		{"unterminated placeholder", with(func(f *triggerprompt.Fields) { f.PromptTemplate = "Go {{event.type}" }), "launch.prompt_template", "unterminated {{ placeholder"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := triggerprompt.ValidateSealedFields(tc.fields)
			var verr *triggerprompt.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("ValidateSealedFields() = %v, want *ValidationError", err)
			}
			if verr.Field != tc.field {
				t.Fatalf("Field = %q, want %q (reason %q)", verr.Field, tc.field, verr.Reason)
			}
			if verr.Reason != tc.wantReason {
				t.Fatalf("Reason = %q, want %q", verr.Reason, tc.wantReason)
			}
		})
	}
}
