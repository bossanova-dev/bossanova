package credmaterialize

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMaterializeClaude_refusesAThirdPartyProfile(t *testing.T) {
	store := &fakeStore{blob: []byte(`{"kind":"anthropic_compatible","name":"deepseek","api_key":"sk-vendor"}`)}
	m := newTestMaterializer(t, store)

	res, err := m.MaterializeClaude(context.Background(), "acct-1")

	if !errors.Is(err, ErrUpstreamProfile) {
		t.Fatalf("MaterializeClaude err = %v, want ErrUpstreamProfile", err)
	}
	if len(res.Env) != 0 {
		t.Fatalf("env = %v, want none", res.Env)
	}
	if strings.Contains(err.Error(), "sk-vendor") {
		t.Fatalf("error leaks the key: %v", err)
	}
}
