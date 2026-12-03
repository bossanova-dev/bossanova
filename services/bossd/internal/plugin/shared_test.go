package plugin

import (
	"context"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	sharedplugin "github.com/recurser/bossalib/contract/plugin/plugin"

	"github.com/recurser/bossd/internal/ghusage"
)

// TestGeneratePluginCookieUnique asserts that two consecutive calls produce
// distinct cookies — the whole point of the per-startup cookie is that the
// value is not static across daemon runs.
func TestGeneratePluginCookieUnique(t *testing.T) {
	a, err := generatePluginCookie()
	if err != nil {
		t.Fatalf("generatePluginCookie: %v", err)
	}
	b, err := generatePluginCookie()
	if err != nil {
		t.Fatalf("generatePluginCookie: %v", err)
	}
	if a == b {
		t.Fatalf("expected distinct cookies, got %q twice", a)
	}
	// 32 random bytes → 64 hex chars.
	if len(a) != 64 || len(b) != 64 {
		t.Fatalf("unexpected cookie length: len(a)=%d len(b)=%d", len(a), len(b))
	}
}

// TestNewHandshakeWiresCookie asserts that NewHandshake threads the supplied
// cookie into MagicCookieValue while keeping the shared key/version.
func TestNewHandshakeWiresCookie(t *testing.T) {
	h := NewHandshake("cookie-abc")
	if h.MagicCookieValue != "cookie-abc" {
		t.Errorf("MagicCookieValue = %q, want %q", h.MagicCookieValue, "cookie-abc")
	}
	if h.MagicCookieKey != sharedplugin.MagicCookieKey {
		t.Errorf("MagicCookieKey = %q, want %q", h.MagicCookieKey, sharedplugin.MagicCookieKey)
	}
	if h.ProtocolVersion != uint(sharedplugin.ProtocolVersion) {
		t.Errorf("ProtocolVersion = %d, want %d", h.ProtocolVersion, sharedplugin.ProtocolVersion)
	}
}

// TestNewVersionedPluginMapHasAllTypes guards against the plugin set
// accidentally dropping a type when future versions are added.
func TestNewVersionedPluginMapHasAllTypes(t *testing.T) {
	m := NewVersionedPluginMap(nil, "")
	current, ok := m[sharedplugin.ProtocolVersion]
	if !ok {
		t.Fatalf("expected entry for ProtocolVersion=%d", sharedplugin.ProtocolVersion)
	}
	if len(m) != 1 {
		t.Fatalf("versioned plugin map offers %d protocol versions, want only ProtocolVersion=%d", len(m), sharedplugin.ProtocolVersion)
	}
	if _, ok := m[sharedplugin.ProtocolVersionV1]; ok {
		t.Fatalf("legacy ProtocolVersion=%d must not negotiate unsafe managed MCP fields", sharedplugin.ProtocolVersionV1)
	}
	if _, ok := m[sharedplugin.ProtocolVersionV2]; ok {
		t.Fatalf("legacy ProtocolVersion=%d must not negotiate: it ignores the repo-trust fields", sharedplugin.ProtocolVersionV2)
	}
	if _, ok := m[sharedplugin.ProtocolVersionV3]; ok {
		t.Fatal("v3 must not negotiate: it uses the retired runner start RPC")
	}
	if _, ok := m[sharedplugin.ProtocolVersionV4]; ok {
		t.Fatal("v4 must not negotiate: it uses the retired MaterializeAccount RPC")
	}
	if _, ok := m[sharedplugin.ProtocolVersionV5]; ok {
		t.Fatal("v5 must not negotiate: the host omits the session automation flag")
	}
	for _, typ := range []string{
		sharedplugin.PluginTypeTaskSource,
		sharedplugin.PluginTypeWorkflow,
	} {
		if _, ok := current[typ]; !ok {
			t.Errorf("plugin type %q missing from v%d set", typ, sharedplugin.ProtocolVersion)
		}
	}
}

// TestPluginHostCallsCarryThePluginUsageLabel pins that every unary host call
// a plugin makes runs under its plugin:<name> GitHub usage label.
func TestPluginHostCallsCarryThePluginUsageLabel(t *testing.T) {
	agentRunnerHost := func(m map[int]goplugin.PluginSet) sharedplugin.HostServiceRegistrar {
		return m[sharedplugin.ProtocolVersion][sharedplugin.PluginTypeAgentRunner].(*sharedplugin.AgentRunnerPlugin).HostService
	}
	if agentRunnerHost(NewVersionedPluginMap(nil, "dependabot")) != nil {
		t.Fatal("a nil host must stay nil so no callback door is served")
	}
	inner := &recordingRegistrar{}
	wrapped := agentRunnerHost(NewVersionedPluginMap(inner, "dependabot"))
	optioner, ok := wrapped.(sharedplugin.HostServerOptioner)
	if !ok {
		t.Fatalf("%T does not add host server options", wrapped)
	}
	srv := grpc.NewServer(optioner.HostServerOptions()...)
	defer srv.Stop()
	wrapped.Register(srv)
	if !inner.registered {
		t.Fatal("Register did not reach the wrapped host service")
	}

	var got string
	_, _ = wrapped.(usageLabelledHostService).unaryLabeler()(context.Background(), nil, &grpc.UnaryServerInfo{},
		func(ctx context.Context, _ any) (any, error) {
			got = ghusage.LabelFrom(ctx)
			return nil, nil
		})
	if got != "plugin:dependabot" {
		t.Fatalf("host call label = %q, want plugin:dependabot", got)
	}
}

type recordingRegistrar struct{ registered bool }

func (r *recordingRegistrar) Register(*grpc.Server) { r.registered = true }
