package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/recurser/boss/cmd/docsref"
)

// docsReferencePath is the committed reference data, relative to the
// services/boss module root, where `make gen-docs-reference` runs.
const docsReferencePath = "../docs/reference/surface.json"

func newGenDocsReferenceCmd() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:    "gen-docs-reference",
		Short:  "Regenerate the docs site's CLI, MCP and API reference data",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ref, err := docsref.Build(cmd.Context(), rootCmd())
			if err != nil {
				return err
			}
			want, err := docsref.Marshal(ref)
			if err != nil {
				return err
			}
			if !check {
				// #nosec G306 -- public docs data, committed to the repository.
				return os.WriteFile(docsReferencePath, want, 0o644)
			}
			got, err := os.ReadFile(docsReferencePath)
			if err != nil {
				return fmt.Errorf("read docs reference: %w", err)
			}
			if !bytes.Equal(got, want) {
				return fmt.Errorf("%s is stale — run `make gen-docs-reference`", docsReferencePath)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Exit non-zero if the committed data is stale; do not write")
	return cmd
}
