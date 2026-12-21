package server

import (
	"context"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/plugin"
)

// ListPlugins returns the runtime status of every plugin the daemon
// attempted to load this run. Loaded plugins are reported alongside
// disabled and failed entries so an operator with a typo'd path or a
// stale binary on disk can debug it without grepping the daemon log.
func (s *Server) ListPlugins(_ context.Context, _ *connect.Request[pb.ListPluginsRequest]) (*connect.Response[pb.ListPluginsResponse], error) {
	out := &pb.ListPluginsResponse{}
	if s.pluginHost == nil {
		return connect.NewResponse(out), nil
	}
	for _, p := range s.pluginHost.AllPlugins() {
		out.Plugins = append(out.Plugins, &pb.InstalledPlugin{
			Name:         p.Name,
			Path:         p.Path,
			Enabled:      p.Enabled,
			Status:       installedPluginStatus(p),
			Capabilities: append([]string(nil), p.Capabilities...),
			Error:        p.Error,
		})
	}
	return connect.NewResponse(out), nil
}

// installedPluginStatus collapses (Enabled, Loaded, Error) into the
// proto enum surfaced to the CLI.
func installedPluginStatus(p plugin.Status) pb.InstalledPlugin_Status {
	switch {
	case p.Loaded:
		return pb.InstalledPlugin_STATUS_LOADED
	case !p.Enabled:
		return pb.InstalledPlugin_STATUS_DISABLED
	default:
		return pb.InstalledPlugin_STATUS_LOAD_FAILED
	}
}
