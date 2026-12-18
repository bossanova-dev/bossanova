package apiversion_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/recurser/bossalib/apiversion"
)

// macAPIVersionRE extracts the apiVersion constant the Mac's cloud client stamps
// onto every request (lib/bossanova-kit/Sources/BossClient/CloudBackend.swift).
// Swift cannot import the Go registry, so this guard ties the hardcoded constant
// back to the Go source of truth, as webversion_test.go does for the web.
var macAPIVersionRE = regexp.MustCompile(`apiVersion\s*=\s*"([0-9]{4}-[0-9]{2}-[0-9]{2})"`)

func readMacAPIVersion(t *testing.T) apiversion.Version {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// thisFile = <repo>/lib/bossalib/apiversion/macversion_test.go
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	backendSwift := filepath.Join(repoRoot, "lib", "bossanova-kit", "Sources", "BossClient", "CloudBackend.swift")

	data, err := os.ReadFile(backendSwift)
	if err != nil {
		t.Fatalf("reading CloudBackend.swift (%s): %v", backendSwift, err)
	}
	m := macAPIVersionRE.FindSubmatch(data)
	if m == nil {
		t.Fatalf("could not find apiVersion = \"YYYY-MM-DD\" in %s", backendSwift)
	}
	return apiversion.Version(m[1])
}

// TestMacAPIVersion_IsSupported asserts the version baked into the Mac client is
// a member of the production registry, so the two never silently drift.
func TestMacAPIVersion_IsSupported(t *testing.T) {
	macVersion := readMacAPIVersion(t)
	reg := apiversion.DefaultRegistry()
	if !reg.IsSupported(macVersion) {
		t.Errorf("Mac apiVersion %q is not in the production registry %v; update lib/bossanova-kit/Sources/BossClient/CloudBackend.swift or the registry",
			macVersion, reg.All())
	}
}

// TestMacAPIVersion_ReceivesSealedBodies asserts the Mac pins at or past every
// version at which bosso started sending sealed bodies instead of stripping them
// for older pins. The Mac opens sealed sessions, saved views, user preferences,
// agent accounts and organization notes with its device keys, so a pin below any
// of these versions makes bosso down-convert every one of those records to a
// blank header: titles, branches and review pages vanish from the app while every
// request still succeeds.
func TestMacAPIVersion_ReceivesSealedBodies(t *testing.T) {
	macVersion := readMacAPIVersion(t)
	reg := apiversion.DefaultRegistry()
	sealedChanges := []apiversion.VersionChange{
		apiversion.SealedSessionBodiesChange{},
		apiversion.SealedPersonalStoresChange{},
		apiversion.SealedOrganizationNotesChange{},
	}
	for _, change := range sealedChanges {
		if sealedAt := change.Version(); reg.Newer(sealedAt, macVersion) {
			t.Errorf("Mac apiVersion = %q is older than %q, the version %T starts serving sealed bodies at; bosso strips every sealed_body for this pin, so the Mac renders blank records. Bump lib/bossanova-kit/Sources/BossClient/CloudBackend.swift",
				macVersion, sealedAt, change)
		}
	}
}
