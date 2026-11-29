// Package ghlabel lists and creates GitHub repository labels through the gh CLI.
package ghlabel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	callTimeout = 15 * time.Second
	waitDelay   = 5 * time.Second
	listLimit   = 1000
)

// Client lists and creates GitHub repository labels through the gh CLI.
// The zero value invokes gh directly with a 15-second per-call timeout.
type Client struct {
	Run func(ctx context.Context, args ...string) ([]byte, error)
}

// Creator creates a single label in a GitHub repository.
type Creator interface {
	CreateLabel(ctx context.Context, repository, name string) error
}

func (c Client) run(ctx context.Context, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Run != nil {
		return c.Run(ctx, args...)
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	cmd := exec.CommandContext(callCtx, "gh", args...)
	cmd.WaitDelay = waitDelay
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// List returns the label names present in repository, failing if the listing
// is truncated at the 1000-label limit.
func (c Client) List(ctx context.Context, repository string) ([]string, error) {
	data, err := c.run(ctx, "label", "list", "--repo", repository, "--limit", "1000", "--json", "name")
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("list GitHub labels failed: %w", ctxErr)
		}
		return nil, fmt.Errorf("list GitHub labels failed; check gh repository access")
	}
	var labels []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &labels); err != nil {
		return nil, fmt.Errorf("unreadable GitHub labels")
	}
	if len(labels) >= listLimit {
		return nil, fmt.Errorf("GitHub label listing truncated at 1000; nothing written")
	}
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		names = append(names, label.Name)
	}
	return names, nil
}

// Create creates name in repository. When gh label create fails, it re-lists
// repository labels and treats a case-insensitive match as success.
func (c Client) Create(ctx context.Context, repository, name string) error {
	if _, err := c.run(ctx, "label", "create", name, "--repo", repository); err == nil {
		return nil
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("create GitHub label %q failed: %w", name, ctxErr)
	}
	labels, err := c.List(ctx, repository)
	if err == nil {
		for _, existing := range labels {
			if strings.EqualFold(existing, name) {
				return nil
			}
		}
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("create GitHub label %q failed: %w", name, ctxErr)
	}
	return fmt.Errorf("create GitHub label %q failed; check gh repository write access", name)
}

func (c Client) CreateLabel(ctx context.Context, repository, name string) error {
	return c.Create(ctx, repository, name)
}

// Missing returns the names in required that are absent from existing,
// compared case-insensitively and preserving the order of required.
func Missing(required, existing []string) []string {
	have := make(map[string]struct{}, len(existing))
	for _, name := range existing {
		have[strings.ToLower(name)] = struct{}{}
	}
	var missing []string
	for _, name := range required {
		if _, ok := have[strings.ToLower(name)]; !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// CreateMissing creates each label in names through w, stopping at the first
// failure and returning every label created before the error.
func CreateMissing(ctx context.Context, w Creator, repository string, names []string) ([]string, error) {
	var created []string
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return created, err
		}
		if err := w.CreateLabel(ctx, repository, name); err != nil {
			return created, err
		}
		created = append(created, name)
	}
	return created, nil
}

// MissingRemedy formats the operator guidance line naming missing labels and
// the command to create them, or returns the empty string when names is empty.
func MissingRemedy(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("GitHub labels missing: %s; run boss init --merge --create-labels", strings.Join(names, ", "))
}
