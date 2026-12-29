// Package plannedtickets reads the tickets that are ready to build, with the
// tracker reader of the installed boss-build skill, so that it finds what an
// unattended build would.
package plannedtickets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/adapter/skilltool"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/domain/repotrust"
)

const timeout = time.Minute

// ErrNoReader means that the repository's tickets cannot be read here: the
// skill is not installed, or the repository's own configuration is not trusted.
var ErrNoReader = errors.New("planned tickets cannot be read for this repository")

var ticketID = regexp.MustCompile(`^#?[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Reader runs the tracker reader in a repository's checkout.
type Reader struct {
	// Options adds a repository's tracker keys to a command.
	Options func(repo *models.Repo, command string) gatecmd.Options
	// Script is found among the installed skills when empty.
	Script string
}

type ticket struct {
	Identifier     string `json:"identifier"`
	Title          string `json:"title"`
	URL            string `json:"url"`
	Priority       int    `json:"priority"`
	Estimate       *int   `json:"estimate"`
	BlockerVerdict string `json:"blockerVerdict"`
}

// ListPlanned returns the tickets an unattended build would take, in its order.
func (r *Reader) ListPlanned(ctx context.Context, repo *models.Repo) ([]domain.PlannedTicket, error) {
	out, err := r.run(ctx, repo, "list-planned", "--limit", "50")
	if err != nil {
		return nil, err
	}
	var rows []ticket
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("read the planned tickets: %w", err)
	}
	var tickets []domain.PlannedTicket
	for _, row := range rows {
		if row.BlockerVerdict == "blocked" || !ticketID.MatchString(row.Identifier) {
			continue
		}
		tickets = append(tickets, domain.PlannedTicket{ID: row.Identifier, Title: row.Title, URL: row.URL, Priority: row.Priority, Estimate: row.Estimate})
	}
	return tickets, nil
}

// GetEstimate returns the estimate of one ticket, nil without one.
func (r *Reader) GetEstimate(ctx context.Context, repo *models.Repo, id string) (*int, error) {
	if !ticketID.MatchString(id) {
		return nil, fmt.Errorf("%q is not a ticket", id)
	}
	dir, err := os.MkdirTemp("", "boss-ticket-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "ticket.json")
	if _, err := r.run(ctx, repo, "read-issue", "--id", id, "--out-file", file); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var row ticket
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, fmt.Errorf("read ticket %s: %w", id, err)
	}
	return row.Estimate, nil
}

func (r *Reader) run(ctx context.Context, repo *models.Repo, args ...string) ([]byte, error) {
	// The reader loads the repository's own configuration, which can be code.
	if !repotrust.Allowed(repo) {
		return nil, ErrNoReader
	}
	tool := skilltool.Runner{Options: r.Options, Script: r.Script, Timeout: timeout, Name: filepath.Join("boss-build", "toolbox", "tracker", "cli.mjs")}
	out, err := tool.Run(ctx, repo, args...)
	if errors.Is(err, skilltool.ErrNotInstalled) {
		return nil, ErrNoReader
	}
	return out, err
}
