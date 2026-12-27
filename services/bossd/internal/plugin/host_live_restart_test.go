package plugin

import (
	"context"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/recurser/bossalib/kit/config"
)

// The health check can see a plugin exit just as a person replaces or removes
// its agent. Starting it again would write its old settings over the new ones.
func TestAPluginTakenAwayIsNotRestarted(t *testing.T) {
	h := newHostForTest(nil)
	launches := 0
	h.launchPluginFn = func(context.Context, config.PluginConfig) (managedPlugin, error) {
		launches++
		return managedPlugin{}, context.Canceled
	}
	dead := managedPlugin{cfg: config.PluginConfig{Name: "goose"}, client: &goplugin.Client{}}
	h.plugins = []managedPlugin{{cfg: dead.cfg, client: &goplugin.Client{}}}
	h.restartIfLive(t.Context(), dead)
	if launches != 0 || h.restartState["goose"] != nil {
		t.Fatalf("%d launches, state %+v", launches, h.restartState["goose"])
	}
}
