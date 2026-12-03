package skillconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossd/internal/domain"
)

func TestResolveTrackerMCPServer(t *testing.T) {
	node := requireNode(t)
	for _, tt := range []struct{ name, config, want string }{
		{"explicit", `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"mcpServer":"my-linear"}}}`, "my-linear"},
		{"default", `{"adapters":{"tracker":"linear"}}`, "linear"},
		{"github", `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"example/repo"}}}`, ""},
		{"unknown", `{"adapters":{"tracker":"custom"}}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := initGitRepo(t, "")
			if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(tt.config), 0o644); err != nil {
				t.Fatal(err)
			}
			runner := &Runner{Node: node, Home: t.TempDir()}
			fields := runner.ResolveRepoSetup(t.Context(), domain.RepoSetupRequest{Dir: dir})
			for _, f := range fields {
				if f.ErrorMessage != "" {
					t.Fatal(f.ErrorMessage)
				}
				if f.Key == "tracker_mcp_server" {
					if f.Value != tt.want {
						t.Fatalf("got %q want %q", f.Value, tt.want)
					}
					return
				}
			}
			t.Fatal("tracker_mcp_server missing")
		})
	}
}
