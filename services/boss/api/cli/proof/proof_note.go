package proof

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
)

const proofMarker = "<!-- boss-proof:"

var errNoProofNote = errors.New("no proof note with a page URL was found on the pull request")

func newestProofPage(bodies []string) (string, bool) {
	for i := len(bodies) - 1; i >= 0; i-- {
		lines := strings.Split(bodies[i], "\n")
		for j := len(lines) - 1; j >= 0; j-- {
			if page, ok := proofLinePage(strings.TrimSpace(lines[j])); ok {
				return page, true
			}
		}
	}
	return "", false
}

func proofLinePage(line string) (string, bool) {
	payload, ok := strings.CutPrefix(line, proofMarker)
	if !ok {
		return "", false
	}
	payload, ok = strings.CutSuffix(payload, "-->")
	if !ok {
		return "", false
	}
	var wire struct {
		Page string `json:"page"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(payload)), &wire) != nil {
		return "", false
	}
	u, err := url.Parse(wire.Page)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", false
	}
	return wire.Page, true
}

func readProofNoteWithGH(ctx context.Context, dir string, prNumber int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", strconv.Itoa(prNumber), "--json", "comments")
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("gh pr view %d: %w: %s", prNumber, err, strings.TrimSpace(stderr.String()))
	}
	return trustedProofPage(out.Bytes(), prNumber)
}

// trustedProofPage reads the newest proof page from gh's comments JSON,
// skipping comments whose authors bossd's evidence reader would also drop.
func trustedProofPage(viewJSON []byte, prNumber int) (string, error) {
	var view struct {
		Comments []struct {
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
			AuthorAssociation string `json:"authorAssociation"`
			Body              string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(viewJSON, &view); err != nil {
		return "", fmt.Errorf("read gh pr view %d: %w", prNumber, err)
	}
	bodies := make([]string, 0, len(view.Comments))
	for _, c := range view.Comments {
		if vcs.IsTrustedReviewAuthor(c.Author.Login, c.AuthorAssociation) {
			bodies = append(bodies, c.Body)
		}
	}
	page, ok := newestProofPage(bodies)
	if !ok {
		return "", errNoProofNote
	}
	return page, nil
}
