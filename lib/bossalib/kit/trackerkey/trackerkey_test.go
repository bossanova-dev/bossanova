package trackerkey

import (
	"maps"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	long := strings.Repeat("A", maxNameLength-len("_LINEAR_API_KEY")) + "_LINEAR_API_KEY"
	for _, name := range []string{"ISSUES_LINEAR_API_KEY", "LINEAR_API_KEY_ISSUES", "A1_LINEAR_API_KEY_B_2", long} {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{
		"", "PATH", "ANTHROPIC_API_KEY", "issues_LINEAR_API_KEY", "1_LINEAR_API_KEY", "_LINEAR_API_KEY", "XLINEAR_API_KEY",
		"LINEAR_API_KEY_", "LINEAR_API_KEYS", "ISSUES_LINEAR_API_KEY\n", "ISSUES_LINEAR_API_KEY=x", "A" + long, "lin_api_fake_pasted",
	} {
		err := ValidateName(name)
		if err == nil {
			t.Errorf("ValidateName(%q) = nil, want an error", name)
			continue
		}
		if name == "lin_api_fake_pasted" && strings.Contains(err.Error(), name) {
			t.Error("the error quotes a rejected name that may be a pasted key")
		}
	}
	if err := ValidateName(DefaultName); err == nil || !strings.Contains(err.Error(), "--linear-key-stdin") {
		t.Errorf("ValidateName(LINEAR_API_KEY) = %v, want an error pointing at the Linear key setting", err)
	}
}

func TestValidateValue(t *testing.T) {
	if err := ValidateValue("fake-value"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "  ", "fake\nvalue", "fake\x00value"} {
		err := ValidateValue(value)
		if err == nil {
			t.Errorf("ValidateValue(%q) = nil, want an error", value)
		} else if strings.Contains(err.Error(), "fake") {
			t.Error("the error quotes the value")
		}
	}
}

func TestWithheld(t *testing.T) {
	keys := map[string]string{"A_LINEAR_API_KEY": "stored-a", "B_LINEAR_API_KEY": "stored-b"}
	env := map[string]string{"A_LINEAR_API_KEY": "from-env"}
	FillEnv(env, Withheld(keys), nil)
	if want := map[string]string{"A_LINEAR_API_KEY": "from-env", "B_LINEAR_API_KEY": ""}; !maps.Equal(env, want) {
		t.Errorf("env = %v, want %v", env, want)
	}
	if keys["A_LINEAR_API_KEY"] != "stored-a" {
		t.Error("the stored keys changed")
	}
}

func TestFillEnv(t *testing.T) {
	env := map[string]string{"A_LINEAR_API_KEY": "from-env"}
	FillEnv(env, map[string]string{"A_LINEAR_API_KEY": "stored-a", "B_LINEAR_API_KEY": "stored-b"}, []Team{
		{KeyEnv: "A_LINEAR_API_KEY"}, {KeyEnv: "B_LINEAR_API_KEY"}, {KeyEnv: "C_LINEAR_API_KEY"}, {KeyEnv: DefaultName}, {},
	})
	want := map[string]string{"A_LINEAR_API_KEY": "from-env", "B_LINEAR_API_KEY": "stored-b", "C_LINEAR_API_KEY": "", "LINEAR_API_KEY": ""}
	if !maps.Equal(env, want) {
		t.Fatalf("env = %v, want %v", env, want)
	}
}
