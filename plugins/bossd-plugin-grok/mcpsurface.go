package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	mcpSurfaceTimeout   = 25 * time.Second
	mcpToolNameLimit    = 200
	mcpSurfaceSource    = "grok mcp doctor --json"
	mcpProjectFile      = ".mcp.json"
	mcpUserConfigSource = "config"
	mcpUserConfigFile   = "~/.grok/config.toml"
	mcpHealthy          = "connected"
)

// mcpToolRe reads one tool of `grok mcp list-tools`, "- <name> (<description>)".
var mcpToolRe = regexp.MustCompile(`^- (\S+)(?: \(|$)`)

type mcpDoctorServer struct {
	Name    string `json:"name"`
	Source  string `json:"source"`
	Healthy bool   `json:"healthy"`
	Checks  []struct {
		Passed bool   `json:"passed"`
		Label  string `json:"label"`
		Detail string `json:"detail"`
	} `json:"checks"`
}

// DescribeMCPSurface starts every MCP server grok would load in the directory
// and lists its tools. `mcp doctor` is the one command that also covers the
// repository's .mcp.json; it leaves out servers the user turned off.
func (s *Server) DescribeMCPSurface(ctx context.Context, req *bossanovav1.DescribeMCPSurfaceRequest) (*bossanovav1.DescribeMCPSurfaceResponse, error) {
	resp := &bossanovav1.DescribeMCPSurfaceResponse{SourceLabel: mcpSurfaceSource, ProbedAt: timestamppb.Now()}
	if err := requireTrustedProject(req.GetProjectTrust()); err != nil {
		resp.ProbeError = err.Error()
		return resp, nil
	}
	ctx, cancel := context.WithTimeout(ctx, mcpSurfaceTimeout)
	defer cancel()
	workDir := firstNonEmpty(strings.TrimSpace(req.GetWorkDir()), os.TempDir())
	servers, err := s.runner.mcpServers(ctx, workDir, req.GetProbeEnv())
	if err != nil {
		resp.ProbeError = err.Error()
		return resp, nil
	}

	resp.Servers = make([]*bossanovav1.MCPServerReport, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		resp.Servers[i] = server.report()
		if !server.Healthy {
			continue
		}
		wg.Go(func() {
			s.runner.addMCPTools(ctx, workDir, resp.Servers[i], req.GetProbeEnv())
		})
	}
	wg.Wait()
	return resp, nil
}

func (r *Runner) mcpServers(ctx context.Context, workDir string, env map[string]string) ([]mcpDoctorServer, error) {
	// A server that fails its checks also fails the command, after the report.
	out, runErr := r.runGrok(ctx, workDir, []string{"mcp", "doctor", "--json"}, nil, env)
	var report struct {
		Servers []mcpDoctorServer `json:"servers"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		if runErr != nil {
			return nil, runErr
		}
		return nil, fmt.Errorf("decode grok mcp doctor: %w", err)
	}
	return report.Servers, nil
}

func (d mcpDoctorServer) report() *bossanovav1.MCPServerReport {
	report := &bossanovav1.MCPServerReport{
		Name:           d.Name,
		IsDeclared:     true,
		ToolNamePrefix: d.Name + "__",
		AuthStatus:     mcpHealthy,
	}
	if !d.Healthy {
		report.AuthStatus = "failed"
		for _, check := range d.Checks {
			if !check.Passed {
				report.AuthStatus = check.Label
			}
		}
	}
	switch d.Source {
	case mcpProjectFile:
		report.Source, report.SourceDetail = bossanovav1.MCPServerSource_MCP_SERVER_SOURCE_REPO_FILE, mcpProjectFile
	case mcpUserConfigSource:
		report.Source, report.SourceDetail = bossanovav1.MCPServerSource_MCP_SERVER_SOURCE_USER_CONFIG, mcpUserConfigFile
	default:
		report.Source = bossanovav1.MCPServerSource_MCP_SERVER_SOURCE_UNKNOWN
	}
	return report
}

// addMCPTools lists one server's tools. A server that passed its checks and
// then failed here stays declared, with no tools.
func (r *Runner) addMCPTools(ctx context.Context, workDir string, report *bossanovav1.MCPServerReport, env map[string]string) {
	out, err := r.runGrok(ctx, workDir, []string{"mcp", "list-tools", report.GetName()}, nil, env)
	if err != nil {
		r.logger.Warn().Str("server", report.GetName()).Msg("grok could not list an MCP server's tools")
		return
	}
	var names []string
	for line := range strings.SplitSeq(out, "\n") {
		if m := mcpToolRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			names = append(names, report.GetToolNamePrefix()+m[1])
		}
	}
	slices.Sort(names)
	report.ToolCount = int32(len(names))
	if len(names) > mcpToolNameLimit {
		names, report.IsTruncated = names[:mcpToolNameLimit], true
	}
	report.ToolNames = names
}
