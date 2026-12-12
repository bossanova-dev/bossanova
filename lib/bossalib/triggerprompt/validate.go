package triggerprompt

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNameRunes          = 100
	MaxPromptTemplateSize = 16 * 1024
	MaxGateScriptPathLen  = 512
	MaxGateTimeoutSeconds = 300
)

var skillNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9:_-]{0,63}$`)

// ValidationError is a rejected user-written trigger field. Field names the
// offending proto field path (e.g. "launch.prompt_template").
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return e.Field + ": " + e.Reason
}

func invalid(field, reason string) error {
	return &ValidationError{Field: field, Reason: reason}
}

// ValidateSealedFields checks the user-written trigger fields that are sealed
// before upload: name, prompt template, skill name, gate script path/timeout,
// and placeholder references against payload_fields. Every sealing client calls
// this before encrypting so errors match what bosso used to return.
func ValidateSealedFields(f Fields) error {
	if err := validateName(f.Name); err != nil {
		return err
	}
	if err := validateLaunch(f.PromptTemplate, f.SkillName); err != nil {
		return err
	}
	if err := validateGate(f.GateScriptPath, f.GateTimeoutSeconds); err != nil {
		return err
	}
	return validateTemplate(f.PromptTemplate, f.PayloadFields)
}

func validateName(name string) error {
	if strings.TrimSpace(name) == "" {
		return invalid("name", "name is required")
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameRunes {
		return invalid("name", fmt.Sprintf("must be valid text of at most %d characters", MaxNameRunes))
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return invalid("name", "must not contain control characters")
	}
	return nil
}

func validateLaunch(tmpl, skill string) error {
	if tmpl == "" {
		return invalid("launch.prompt_template", "prompt template is required")
	}
	if len(tmpl) > MaxPromptTemplateSize {
		return invalid("launch.prompt_template", fmt.Sprintf("must be at most %d bytes", MaxPromptTemplateSize))
	}
	if skill != "" && !skillNameRE.MatchString(skill) {
		return invalid("launch.skill_name", "must match "+skillNameRE.String())
	}
	return nil
}

// ValidateGateScriptPath validates a non-empty repo-relative gate script path.
func ValidateGateScriptPath(p string) error {
	switch {
	case p == "":
		return invalid("gate.script_path", "script path is required")
	case len(p) > MaxGateScriptPathLen:
		return invalid("gate.script_path", fmt.Sprintf("must be at most %d bytes", MaxGateScriptPathLen))
	case !utf8.ValidString(p) || strings.IndexFunc(p, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
		return invalid("gate.script_path", "must not contain whitespace or control characters")
	case strings.HasPrefix(p, "/"):
		return invalid("gate.script_path", "must be relative to the repo root, e.g. scripts/has-work.sh")
	case p == ".." || strings.HasPrefix(p, "../") || strings.HasSuffix(p, "/..") || strings.Contains(p, "/../"):
		return invalid("gate.script_path", `must not contain a ".." segment`)
	case path.Clean(p) != p || p == ".":
		return invalid("gate.script_path", "must be a clean file path, e.g. scripts/has-work.sh")
	}
	return nil
}

func validateGate(p string, timeoutSeconds int32) error {
	if timeoutSeconds < 0 || timeoutSeconds > MaxGateTimeoutSeconds {
		return invalid("gate.timeout_seconds", fmt.Sprintf("must be between 0 and %d", MaxGateTimeoutSeconds))
	}
	if p == "" {
		if timeoutSeconds != 0 {
			return invalid("gate.timeout_seconds", "requires gate.script_path")
		}
		return nil
	}
	return ValidateGateScriptPath(p)
}

func validateTemplate(tmpl string, payloadFields []string) error {
	declared := make(map[string]bool, len(payloadFields))
	for _, p := range payloadFields {
		declared[payloadPlaceholderPrefix+p] = true
	}
	_, err := expandPlaceholders(tmpl, func(key string) (string, bool) {
		_, isEvent := eventPlaceholders[key]
		return "", isEvent || key == triggerNamePlaceholder || declared[key]
	})
	if err != nil {
		return invalid("launch.prompt_template", err.Error())
	}
	return nil
}
