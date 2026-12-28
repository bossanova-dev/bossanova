package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/boss/cmd/docsref"
)

// TestDocsReferenceMatchesGenerated keeps the docs site honest: a command, flag,
// MCP tool or API method that changes without `make gen-docs-reference` fails here.
func TestDocsReferenceMatchesGenerated(t *testing.T) {
	ref, err := docsref.Build(t.Context(), rootCmd())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want, err := docsref.Marshal(ref)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	// The package directory is two levels below the module root, where the generator runs.
	got, err := os.ReadFile(filepath.Join("..", "..", docsReferencePath))
	if err != nil {
		t.Fatalf("read docs reference: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s is stale, run `make gen-docs-reference`", docsReferencePath)
	}
}
