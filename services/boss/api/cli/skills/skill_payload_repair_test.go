package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/plugin/skillpayload"
)

// TestDirtySkillPayloadRefusalNamesItsRepair: an interrupted skill rewrite
// leaves a dirty generation that every gate refuses. The refusal blocked a
// verify for two days because it named no way out, so it must carry the repair
// command, and the clean generation that repair records must let the gate pass.
func TestDirtySkillPayloadRefusalNamesItsRepair(t *testing.T) {
	g := newTestGroup()
	root := t.TempDir()
	srcRoot := writeSkillSources(t, root, skillpayload.SkillsFS)
	generationPath := filepath.Join(root, ".git", skillSourceRewriteGeneration)
	if err := os.WriteFile(generationPath, []byte(skillSourceRewriteGenerationDirtyPrefix+"1700000000000\n"), 0o600); err != nil {
		t.Fatalf("record interrupted rewrite: %v", err)
	}

	_, err := g.snapshotCheckoutSkillFS(srcRoot)
	if err == nil {
		t.Fatal("snapshotCheckoutSkillFS accepted a dirty skill payload")
	}
	if !strings.Contains(err.Error(), skillPayloadRepairCommand) {
		t.Fatalf("dirty payload refusal %q does not name the repair %q", err, skillPayloadRepairCommand)
	}

	// What the repair leaves behind on success: a completed generation token.
	if err := os.WriteFile(generationPath, []byte("4242-1700000000001-0.5\n"), 0o600); err != nil {
		t.Fatalf("record repaired rewrite: %v", err)
	}
	if _, err := g.snapshotCheckoutSkillFS(srcRoot); err != nil {
		t.Fatalf("snapshotCheckoutSkillFS rejected the repaired payload: %v", err)
	}
}
