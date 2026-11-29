package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/recurser/boss/api/tui/repos"
	"github.com/recurser/boss/internal/adapter/linearadmin"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	repoSkillsConfigFilename = ".boss-skills.json"
	maxSkillsConfigBytes     = 1 << 20
)

type repoLinearLabels struct {
	getenv   func(string) string
	newAdmin func(key string) linearadmin.Admin
}

var _ repos.LinearLabelClient = (*repoLinearLabels)(nil)

func newRepoLinearLabels(getenv func(string) string) *repoLinearLabels {
	return &repoLinearLabels{
		getenv: getenv,
		newAdmin: func(key string) linearadmin.Admin {
			c := linearadmin.New(key)
			if c == nil {
				return nil
			}
			return c
		},
	}
}

type repoLinearLabelConfig struct {
	team       string
	teamKey    string
	wantLabels []string
}

func readRepoSkillsConfigFile(localPath string) ([]byte, bool) {
	root, err := os.OpenRoot(localPath)
	if err != nil {
		return nil, false
	}
	defer func() { _ = root.Close() }()

	info, err := root.Lstat(repoSkillsConfigFilename)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSkillsConfigBytes {
		return nil, false
	}
	f, err := root.Open(repoSkillsConfigFilename)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()

	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSkillsConfigBytes+1))
	if err != nil || len(data) > maxSkillsConfigBytes {
		return nil, false
	}
	return data, true
}

func readRepoLinearLabelConfig(localPath string) (repoLinearLabelConfig, bool) {
	localPath = strings.TrimSpace(localPath)
	if localPath == "" {
		return repoLinearLabelConfig{}, false
	}
	data, ok := readRepoSkillsConfigFile(localPath)
	if !ok {
		return repoLinearLabelConfig{}, false
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return repoLinearLabelConfig{}, false
	}
	var doc struct {
		Adapters struct {
			Tracker string `json:"tracker"`
		} `json:"adapters"`
		TrackerConfig struct {
			Linear struct {
				Team    string         `json:"team"`
				TeamKey string         `json:"teamKey"`
				Labels  map[string]any `json:"labels"`
			} `json:"linear"`
		} `json:"trackerConfig"`
	}
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return repoLinearLabelConfig{}, false
	}
	if tracker := strings.TrimSpace(doc.Adapters.Tracker); tracker != "" && !strings.EqualFold(tracker, "linear") {
		return repoLinearLabelConfig{}, false
	}
	want := make([]string, 0, len(linearadmin.PipelineLabelRoles))
	for _, role := range linearadmin.PipelineLabelRoles {
		name := linearadmin.PipelineLabelDefaults[role]
		if raw, ok := doc.TrackerConfig.Linear.Labels[role]; ok {
			if override, ok := raw.(string); ok {
				if override = strings.TrimSpace(override); override != "" {
					if !isValidLinearLabelName(override) {
						return repoLinearLabelConfig{}, false
					}
					name = override
				}
			}
		}
		want = append(want, name)
	}
	return repoLinearLabelConfig{
		team:       strings.TrimSpace(doc.TrackerConfig.Linear.Team),
		teamKey:    strings.TrimSpace(doc.TrackerConfig.Linear.TeamKey),
		wantLabels: want,
	}, true
}

func (g *repoLinearLabels) resolveKey(repo *pb.Repo) string {
	if repo != nil {
		if key := strings.TrimSpace(repo.GetLinearApiKey()); key != "" {
			return key
		}
	}
	if g.getenv != nil {
		if key := strings.TrimSpace(g.getenv("LINEAR_API_KEY")); key != "" {
			return key
		}
	}
	return ""
}

func (g *repoLinearLabels) LinearLabelTarget(repo *pb.Repo) bool {
	if repo == nil || !repo.GetIsTrusted() {
		return false
	}
	if g.resolveKey(repo) == "" {
		return false
	}
	_, ok := readRepoLinearLabelConfig(repo.GetLocalPath())
	return ok
}

func (g *repoLinearLabels) CheckLinearLabels(ctx context.Context, repo *pb.Repo) (repos.LinearLabelGap, error) {
	if repo == nil {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("check Linear labels", "missing repository")
	}
	if !repo.GetIsTrusted() {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("check Linear labels", "repository is not trusted")
	}
	cfg, ok := readRepoLinearLabelConfig(repo.GetLocalPath())
	if !ok {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("check Linear labels", "invalid skill config")
	}
	var admin linearadmin.Admin
	if key := g.resolveKey(repo); key != "" && g.newAdmin != nil {
		admin = g.newAdmin(key)
	}
	if admin == nil {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("check Linear labels", "missing Linear API key")
	}
	viewer, err := admin.Viewer(ctx)
	if err != nil {
		return repos.LinearLabelGap{}, err
	}
	teams, hasNextPage, err := admin.ListTeams(ctx)
	if err != nil {
		return repos.LinearLabelGap{}, err
	}
	if hasNextPage {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("list Linear teams", "truncated")
	}
	team, ok := linearadmin.ResolveTeam(teams, cfg.team, cfg.teamKey)
	if !ok {
		return repos.LinearLabelGap{}, linearadmin.NewAPIError("resolve Linear team", "team not found")
	}
	teamDisplay := team.Name
	if team.Key != "" {
		teamDisplay = team.Name + " (" + team.Key + ")"
	}
	found, err := admin.FindLabels(ctx, team.ID, cfg.wantLabels)
	if err != nil {
		return repos.LinearLabelGap{}, err
	}
	missing := linearadmin.MissingLabels(found, cfg.wantLabels)
	return repos.LinearLabelGap{
		Workspace: viewer.Organization,
		Team:      teamDisplay,
		TeamID:    team.ID,
		Missing:   missing,
	}, nil
}

func (g *repoLinearLabels) CreateLinearLabels(ctx context.Context, repo *pb.Repo, gap repos.LinearLabelGap) repos.LinearLabelResult {
	if repo == nil || !repo.GetIsTrusted() {
		return linearLabelFailures(gap.Missing, "repository is not trusted")
	}
	var admin linearadmin.Admin
	if key := g.resolveKey(repo); key != "" && g.newAdmin != nil {
		admin = g.newAdmin(key)
	}
	if admin == nil {
		return linearLabelFailures(gap.Missing, "missing Linear API key")
	}
	valid := make([]string, 0, len(gap.Missing))
	for _, name := range gap.Missing {
		if isValidLinearLabelName(name) {
			valid = append(valid, name)
		}
	}
	outcomes := linearadmin.CreateMissing(ctx, admin, gap.TeamID, valid)
	var res repos.LinearLabelResult
	oi := 0
	for _, name := range gap.Missing {
		if !isValidLinearLabelName(name) {
			res.Failed = append(res.Failed, repos.LinearLabelFailure{
				Name:  name,
				Class: "invalid label name",
			})
			continue
		}
		o := outcomes[oi]
		oi++
		if o.Label != nil {
			res.Created = append(res.Created, o.Label.Name)
			continue
		}
		res.Failed = append(res.Failed, repos.LinearLabelFailure{
			Name:  o.Requested,
			Class: o.Class,
		})
	}
	return res
}

func isValidLinearLabelName(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

func linearLabelFailures(missing []string, class string) repos.LinearLabelResult {
	res := repos.LinearLabelResult{
		Failed: make([]repos.LinearLabelFailure, 0, len(missing)),
	}
	for _, name := range missing {
		res.Failed = append(res.Failed, repos.LinearLabelFailure{
			Name:  name,
			Class: class,
		})
	}
	return res
}
