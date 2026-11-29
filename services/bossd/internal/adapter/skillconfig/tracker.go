package skillconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/recurser/bossd/internal/domain"
)

const detectTrackerScript = `import { readFileSync } from 'node:fs'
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
const d = mod.detectTracker({
  user,
  env,
  cwd: file ? dirname(file) : facts.dir,
  home: facts.home,
})
process.stdout.write(JSON.stringify({
  tracker: d.tracker,
  reason: d.reason,
  repository: d.block?.repository ?? '',
}))`

var validTrackerReasons = map[string]bool{
	"explicit":                true,
	"declared-block":          true,
	"multiple-blocks-default": true,
	"env-override":            true,
	"linear-api-key":          true,
	"linear-mcp":              true,
	"github-origin":           true,
	"default":                 true,
}

type trackerWire struct {
	Tracker    string `json:"tracker"`
	Reason     string `json:"reason"`
	Repository string `json:"repository"`
}

func (r *Runner) DetectTracker(ctx context.Context, req domain.TrackerDetectionRequest) (domain.TrackerDetection, error) {
	dir, err := validateReadableDir(req.Dir)
	if err != nil {
		return domain.TrackerDetection{}, err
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
		Dir:          dir,
		HasLinearKey: req.HasLinearKey,
		Override:     override,
		Home:         home,
	}

	out, err := r.run(ctx, detectTrackerScript, facts, home)
	if err != nil {
		return domain.TrackerDetection{}, err
	}
	return decodeTrackerDetection(out)
}

func validateReadableDir(raw string) (string, error) {
	dir := strings.TrimSpace(raw)
	if dir == "" {
		return "", fmt.Errorf("repository has no readable checkout at %q", raw)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("repository has no readable checkout at %s", dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return "", fmt.Errorf("repository has no readable checkout at %s", dir)
	}
	_ = f.Close()
	return dir, nil
}

func decodeTrackerDetection(out []byte) (domain.TrackerDetection, error) {
	var wire trackerWire
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		var obj map[string]any
		if json.Unmarshal(out, &obj) == nil && obj != nil {
			return domain.TrackerDetection{}, fmt.Errorf("%w: %v: %s", ErrShape, err, truncate(out))
		}
		return domain.TrackerDetection{}, fmt.Errorf("%w: %v: %s", ErrBadJSON, err, truncate(out))
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return domain.TrackerDetection{}, fmt.Errorf("%w: trailing output after JSON object: %s", ErrBadJSON, truncate(out))
	}
	if strings.TrimSpace(wire.Tracker) == "" {
		return domain.TrackerDetection{}, fmt.Errorf("%w: empty tracker: %s", ErrShape, truncate(out))
	}
	if !validTrackerReasons[wire.Reason] {
		return domain.TrackerDetection{}, fmt.Errorf("%w: unknown reason %q: %s", ErrShape, wire.Reason, truncate(out))
	}
	if wire.Reason == "github-origin" && strings.TrimSpace(wire.Repository) == "" {
		return domain.TrackerDetection{}, fmt.Errorf("%w: github-origin without repository: %s", ErrShape, truncate(out))
	}
	return domain.TrackerDetection{
		Tracker:          wire.Tracker,
		Reason:           wire.Reason,
		GitHubRepository: wire.Repository,
	}, nil
}
