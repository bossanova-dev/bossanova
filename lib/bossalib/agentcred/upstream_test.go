package agentcred

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func validProfileInput() UpstreamProfileInput {
	return UpstreamProfileInput{
		Name:       "deepseek",
		BaseURL:    "https://api.deepseek.com/anthropic/",
		AuthScheme: AuthSchemeBearer,
		APIKey:     "sk-vendor-secret-value",
		Models:     ModelMap{Default: "deepseek-v4-flash", Opus: "deepseek-v4-pro"},
	}
}

func TestNewUpstreamProfileRejectsUnsafeOrIncompleteInput(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*UpstreamProfileInput)
		want   string
	}{
		{"http endpoint", func(in *UpstreamProfileInput) { in.BaseURL = "http://api.deepseek.com/anthropic" }, "https"},
		{"userinfo in URL", func(in *UpstreamProfileInput) { in.BaseURL = "https://u:p@api.deepseek.com" }, "credentials"},
		{"query in URL", func(in *UpstreamProfileInput) { in.BaseURL = "https://api.deepseek.com/?k=v" }, "query"},
		{"unknown scheme", func(in *UpstreamProfileInput) { in.AuthScheme = "basic" }, "auth scheme"},
		{"empty key", func(in *UpstreamProfileInput) { in.APIKey = "  " }, "key is empty"},
		{"missing default model", func(in *UpstreamProfileInput) { in.Models.Default = "" }, "default model"},
		{"bad pool name", func(in *UpstreamProfileInput) { in.Name = "Deep Seek" }, "upstream name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validProfileInput()
			tt.mutate(&in)
			_, err := NewUpstreamProfile(in)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("NewUpstreamProfile() error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestUpstreamProfileNeverFormatsItsKey(t *testing.T) {
	p, err := NewUpstreamProfile(validProfileInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if out := fmt.Sprintf(verb, p); strings.Contains(out, "sk-vendor-secret-value") {
			t.Fatalf("%s leaked the key: %s", verb, out)
		}
		if out := fmt.Sprintf(verb, *p); strings.Contains(out, "sk-vendor-secret-value") {
			t.Fatalf("%s of the value leaked the key: %s", verb, out)
		}
	}
	for _, v := range []any{p, *p} {
		out, err := json.Marshal(v)
		if err != nil || strings.Contains(string(out), "sk-vendor-secret-value") {
			t.Fatalf("json.Marshal leaked the key or failed: %s, %v", out, err)
		}
	}
}

func TestUpstreamProfileBlobRoundTrips(t *testing.T) {
	p, err := NewUpstreamProfile(validProfileInput())
	if err != nil {
		t.Fatal(err)
	}
	blob, err := p.Blob()
	if err != nil {
		t.Fatal(err)
	}
	if !IsUpstreamProfileBlob(blob) {
		t.Fatal("serialized profile is not recognized as a profile blob")
	}
	got, err := ParseUpstreamProfile(blob)
	if err != nil {
		t.Fatal(err)
	}
	if got.APIKey.Reveal() != "sk-vendor-secret-value" || got.BaseURL.String() != "https://api.deepseek.com/anthropic" ||
		got.Models != p.Models || got.Scheme != AuthSchemeBearer || got.Name != "deepseek" {
		t.Fatalf("round trip = %+v base=%s, want the input profile", got, got.BaseURL)
	}
}

func TestOAuthTokenIsNotAProfileBlob(t *testing.T) {
	if IsUpstreamProfileBlob([]byte("sk-ant-oat01-" + strings.Repeat("a", 40))) {
		t.Fatal("an Anthropic OAuth token was classified as a third-party profile")
	}
}

func TestModelMapFor(t *testing.T) {
	m := ModelMap{Default: "ds-flash", Opus: "ds-pro"}
	tests := map[string]string{
		"ds-pro":                     "ds-pro",
		"ds-flash":                   "ds-flash",
		"claude-opus-4-1-20250805":   "ds-pro",
		"opus[1m]":                   "ds-pro",
		"claude-sonnet-4-5-20250929": "ds-flash",
		"claude-3-5-haiku-latest":    "ds-flash",
		"fable":                      "ds-flash",
		"":                           "ds-flash",
	}
	for requested, want := range tests {
		if got := m.For(requested); got != want {
			t.Errorf("For(%q) = %q, want %q", requested, got, want)
		}
	}
}

func TestDeclaresUpstreamProfileOnlyForTaggedBlobs(t *testing.T) {
	p, err := NewUpstreamProfile(validProfileInput())
	if err != nil {
		t.Fatal(err)
	}
	blob, err := p.Blob()
	if err != nil {
		t.Fatal(err)
	}
	if !DeclaresUpstreamProfile(blob) {
		t.Fatal("a serialized profile was not recognized")
	}
	for _, other := range []string{`{"access":"a","refresh":"r","id_token":"i"}`, `{"token":{"access_token":"a"}}`, "sk-ant-oat01-token"} {
		if DeclaresUpstreamProfile([]byte(other)) {
			t.Fatalf("%s was mistaken for a profile", other)
		}
	}
}

// A blob the strict parser refuses must still be caught by the guards that
// keep profiles off the cloud and sync paths.
func TestTrailingDataNeitherParsesNorHidesAProfile(t *testing.T) {
	p, err := NewUpstreamProfile(validProfileInput())
	if err != nil {
		t.Fatal(err)
	}
	blob, err := p.Blob()
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{" x", "{}", ` {"kind":"other"}`} {
		padded := append(append([]byte(nil), blob...), suffix...)
		if _, err := ParseUpstreamProfile(padded); err == nil {
			t.Errorf("ParseUpstreamProfile accepted a profile followed by %q", suffix)
		}
		if !DeclaresUpstreamProfile(padded) {
			t.Errorf("a profile followed by %q is hidden from DeclaresUpstreamProfile", suffix)
		}
	}
	if _, err := ParseUpstreamProfile(append(blob, '\n')); err != nil {
		t.Errorf("trailing whitespace refused: %v", err)
	}
}
