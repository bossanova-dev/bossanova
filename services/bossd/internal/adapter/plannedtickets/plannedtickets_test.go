package plannedtickets

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/kit/gatecmd"
	"github.com/recurser/bossalib/models"
)

const reader = `import { writeFileSync } from 'node:fs'
const [verb, ...rest] = process.argv.slice(2)
console.error('a note that is not part of the answer')
if (verb === 'read-issue') {
  writeFileSync(rest[3], JSON.stringify({ identifier: rest[1], estimate: 3 }))
  console.log('{"outcome":"issue-snapshot-written"}')
} else {
  console.log(JSON.stringify([
    { identifier: 'ACM-1', title: process.env.LINEAR_API_KEY, url: 'https://example.com/1', priority: 2, estimate: null, blockerVerdict: 'unblocked' },
    { identifier: 'ACM-2', title: 'Waits for another', blockerVerdict: 'blocked' },
    { identifier: 'ACM-3; rm', title: 'Not a ticket' },
  ]))
}
`

func TestReadsPlannedTickets(t *testing.T) {
	script := filepath.Join(t.TempDir(), "it's a reader.mjs")
	if err := os.WriteFile(script, []byte(reader), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := &models.Repo{LocalPath: t.TempDir(), IsTrusted: true}
	r := &Reader{Script: script, Options: func(repo *models.Repo, command string) gatecmd.Options {
		return gatecmd.Options{Command: command, RepoPath: repo.LocalPath, LinearAPIKey: "the key"}
	}}
	tickets, err := r.ListPlanned(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 1 || tickets[0].ID != "ACM-1" || tickets[0].Title != "the key" || tickets[0].Priority != 2 || tickets[0].Estimate != nil {
		t.Errorf("tickets = %+v", tickets)
	}
	if estimate, err := r.GetEstimate(t.Context(), repo, "ACM-1"); err != nil || estimate == nil || *estimate != 3 {
		t.Errorf("estimate = %v, %v", estimate, err)
	}
	repo.IsTrusted = false
	if _, err := r.ListPlanned(t.Context(), repo); !errors.Is(err, ErrNoReader) {
		t.Errorf("an untrusted repository: %v", err)
	}
}
