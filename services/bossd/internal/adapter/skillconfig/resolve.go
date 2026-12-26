package skillconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

const resolveRepoSetupScript = `import { readFileSync } from 'node:fs'
import { dirname } from 'node:path'
const file = mod.findConfigFile(facts.dir)
let user = {}
if (file) {
  const raw = readFileSync(file, 'utf8')
  user = JSON.parse(raw)
  if (!user || typeof user !== 'object' || Array.isArray(user)) {
    throw new Error('skill-config: ' + file + ' must contain a JSON object')
  }
}
const env = {}
if (facts.hasLinearKey) env.LINEAR_API_KEY = 'present'
if (facts.override === 'linear' || facts.override === 'github') env.TRACKER = facts.override
const config = mod.loadSkillConfig({ cwd: facts.dir, env, home: facts.home, bindTeam: false })
const root = file ? dirname(file) : facts.dir
const rawCommands =
  user.commands && typeof user.commands === 'object' && !Array.isArray(user.commands)
    ? user.commands
    : {}
const detected = mod.detectRepoDefaults({ cwd: root })
const detectedCommands =
  detected.commands && typeof detected.commands === 'object' ? detected.commands : {}
const hasRawAdapter = (kind) =>
  typeof user.adapters?.[kind] === 'string' && user.adapters[kind].length > 0
const trackerDetection = mod.detectTracker({ user, env, cwd: root, home: facts.home })
let trackerSource = 'default'
if (trackerDetection.reason === 'explicit' || trackerDetection.reason === 'declared-block') {
  trackerSource = 'skills_config'
} else if (
  trackerDetection.reason === 'env-override' ||
  trackerDetection.reason === 'linear-api-key' ||
  trackerDetection.reason === 'linear-mcp' ||
  trackerDetection.reason === 'github-origin'
) {
  trackerSource = 'detected'
}
const tracker = mod.adapterFor(config, 'tracker') ?? ''
const tc = mod.trackerConfigFor(config)
const { githubRequiredLabels, GITHUB_DEFAULT_LABELS } = await import(new URL('./tracker/github-config.mjs', skillConfigURL))
const stateRoles = ['unplanned', 'planned', 'inProgress', 'inReview']
const statesOf = (block) => Object.fromEntries(stateRoles.map(role => [role, block?.states?.[role] ?? '']))
const linearLabelsOf = (block) =>
  Object.keys(mod.DEFAULT_PIPELINE_LABELS).map(role => ({kind: 'pipeline', role, name: block?.labels?.[role] ?? ''}))
const trackerLabels = tracker === 'github'
  ? [
      ...Object.entries(GITHUB_DEFAULT_LABELS).map(([role, fallback]) => ({kind: 'pipeline', role, name: tc?.labels?.[role] ?? fallback})),
      ...githubRequiredLabels().filter(label => label.kind === 'ranking'),
    ]
  : linearLabelsOf(tc)
const { ticketTeamEntries } = await import(new URL('./tracker/linear-teams.mjs', skillConfigURL))
const teams = tracker === 'linear' ? ticketTeamEntries(config) : []
const trackerTeam = teams.length
  ? teams.map((entry) => entry.team + ' (' + entry.teamKey + ')').join(', ')
  : typeof tc?.team === 'string' ? tc.team : ''
const publish = mod.adapterFor(config, 'publish') ?? ''
const cmdField = (key) => {
  const value = mod.command(config, key) ?? ''
  let source = 'default'
  if (typeof rawCommands[key] === 'string' && rawCommands[key].length > 0) {
    source = 'skills_config'
  } else if (
    !Object.hasOwn(rawCommands, key) &&
    typeof detectedCommands[key] === 'string' &&
    detectedCommands[key].length > 0
  ) {
    source = 'detected'
  }
  return { value, source }
}
const mergePolicy = mod.verifyAlwaysHumanPaths(config).includes('**')
  ? 'brake'
  : Array.isArray(config.verifyDefaults?.merge?.auto) && config.verifyDefaults.merge.auto.length > 0
    ? 'rules' : 'default'
process.stdout.write(JSON.stringify({
  tracker_states: { value: JSON.stringify(statesOf(tc)), source: trackerSource },
  tracker_labels: { value: JSON.stringify(trackerLabels), source: trackerSource },
  tracker_repository: { value: tc?.repository ?? '', source: trackerSource },
  tracker_team_key: { value: tc?.teamKey ?? '', source: trackerSource },
  ...(teams.length > 0 && {
    tracker_teams: {
      value: JSON.stringify(teams.map((entry) => ({
        team: entry.team,
        teamKey: entry.teamKey,
        apiKeyEnv: entry.apiKeyEnv,
        states: statesOf(entry),
        labels: linearLabelsOf(entry),
      }))),
      source: trackerSource,
    },
  }),
  tracker_mcp_server: { value: tc?.mcpServer ?? '', source: trackerSource },
  tracker_readiness: { value: mod.trackerReadiness(config), source: trackerSource },
  merge_policy: { value: mergePolicy, source: 'skills_config' },
  tracker: {
    value: tracker,
    source: trackerSource,
  },
  tracker_team: {
    value: trackerTeam,
    source: trackerTeam !== '' ? 'skills_config' : 'default',
  },
  command_build: cmdField('build'),
  command_test: cmdField('test'),
  command_lint: cmdField('lint'),
  proof_publisher: {
    value: publish,
    source: hasRawAdapter('publish') ? 'skills_config' : 'default',
  },
}))`

type repoSetupFieldWire struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

type repoSetupWire struct {
	TrackerStates     *repoSetupFieldWire `json:"tracker_states"`
	TrackerLabels     *repoSetupFieldWire `json:"tracker_labels"`
	TrackerRepository *repoSetupFieldWire `json:"tracker_repository"`
	TrackerTeamKey    *repoSetupFieldWire `json:"tracker_team_key"`
	TrackerTeams      *repoSetupFieldWire `json:"tracker_teams"`
	TrackerMCPServer  *repoSetupFieldWire `json:"tracker_mcp_server"`
	TrackerReadiness  *repoSetupFieldWire `json:"tracker_readiness"`
	MergePolicy       *repoSetupFieldWire `json:"merge_policy"`
	Tracker           *repoSetupFieldWire `json:"tracker"`
	TrackerTeam       *repoSetupFieldWire `json:"tracker_team"`
	CommandBuild      *repoSetupFieldWire `json:"command_build"`
	CommandTest       *repoSetupFieldWire `json:"command_test"`
	CommandLint       *repoSetupFieldWire `json:"command_lint"`
	ProofPublisher    *repoSetupFieldWire `json:"proof_publisher"`
}

var validSkillConfigSources = map[string]domain.RepoSetupSource{
	string(domain.RepoSetupSourceDefault):      domain.RepoSetupSourceDefault,
	string(domain.RepoSetupSourceDetected):     domain.RepoSetupSourceDetected,
	string(domain.RepoSetupSourceSkillsConfig): domain.RepoSetupSourceSkillsConfig,
}

var optionalSetupFields = []string{
	domain.RepoSetupKeyTrackerStates,
	domain.RepoSetupKeyTrackerLabels,
	domain.RepoSetupKeyTrackerRepository,
	domain.RepoSetupKeyTrackerTeamKey,
	domain.RepoSetupKeyTrackerTeams,
}

func (r *Runner) ResolveRepoSetup(ctx context.Context, req domain.RepoSetupRequest) []domain.RepoSetupField {
	if r == nil {
		return domain.SkillConfigSetupErrorFields("skill-config resolver is not configured")
	}
	validDir, err := validateReadableDir(req.Dir)
	if err != nil {
		return domain.SkillConfigSetupErrorFields(err.Error())
	}

	override := strings.TrimSpace(req.TrackerOverride)
	if override != "linear" && override != "github" {
		override = ""
	}
	home := r.resolveHome(req.Home)
	facts := struct {
		Dir          string `json:"dir"`
		HasLinearKey bool   `json:"hasLinearKey"`
		Override     string `json:"override"`
		Home         string `json:"home"`
	}{
		Dir:          validDir,
		HasLinearKey: req.HasLinearKey,
		Override:     override,
		Home:         home,
	}

	out, err := r.run(ctx, resolveRepoSetupScript, facts, home)
	if err != nil {
		return domain.SkillConfigSetupErrorFields(err.Error())
	}
	fields, err := decodeRepoSetup(out)
	if err != nil {
		return domain.SkillConfigSetupErrorFields(err.Error())
	}
	return fields
}

func decodeRepoSetup(out []byte) ([]domain.RepoSetupField, error) {
	var wire repoSetupWire
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		var obj map[string]any
		if json.Unmarshal(out, &obj) == nil && obj != nil {
			return nil, fmt.Errorf("%w: %v: %s", ErrShape, err, truncate(out))
		}
		return nil, fmt.Errorf("%w: %v: %s", ErrBadJSON, err, truncate(out))
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing output after JSON object: %s", ErrBadJSON, truncate(out))
	}

	entries := []struct {
		key  string
		wire *repoSetupFieldWire
	}{
		{domain.RepoSetupKeyTracker, wire.Tracker},
		{domain.RepoSetupKeyTrackerTeam, wire.TrackerTeam},
		{domain.RepoSetupKeyCommandBuild, wire.CommandBuild},
		{domain.RepoSetupKeyCommandTest, wire.CommandTest},
		{domain.RepoSetupKeyCommandLint, wire.CommandLint},
		{domain.RepoSetupKeyProofPublisher, wire.ProofPublisher},
		{domain.RepoSetupKeyTrackerReadiness, wire.TrackerReadiness},
		{domain.RepoSetupKeyMergePolicy, wire.MergePolicy},
		{domain.RepoSetupKeyTrackerMCPServer, wire.TrackerMCPServer},
		{domain.RepoSetupKeyTrackerStates, wire.TrackerStates},
		{domain.RepoSetupKeyTrackerLabels, wire.TrackerLabels},
		{domain.RepoSetupKeyTrackerRepository, wire.TrackerRepository},
		{domain.RepoSetupKeyTrackerTeamKey, wire.TrackerTeamKey},
		{domain.RepoSetupKeyTrackerTeams, wire.TrackerTeams},
	}

	fields := make([]domain.RepoSetupField, 0, len(entries))
	for _, entry := range entries {
		if entry.wire == nil && slices.Contains(optionalSetupFields, entry.key) {
			continue
		}
		if entry.wire == nil {
			return nil, fmt.Errorf("%w: missing field %q: %s", ErrShape, entry.key, truncate(out))
		}
		src, ok := validSkillConfigSources[entry.wire.Source]
		if !ok {
			return nil, fmt.Errorf("%w: field %q has unknown source %q: %s", ErrShape, entry.key, entry.wire.Source, truncate(out))
		}
		fields = append(fields, domain.RepoSetupField{
			Key:    entry.key,
			Value:  entry.wire.Value,
			Source: src,
		})
	}
	return fields, nil
}
