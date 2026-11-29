package domain

import "time"

// ProofPageLink is the page URL, key fragment included, of one hosted proof
// page this daemon published for a repository's pull request at one head.
type ProofPageLink struct {
	RepoID      string
	PRNumber    int
	HeadSHA     string
	PageURL     string
	PublishedAt time.Time
}
