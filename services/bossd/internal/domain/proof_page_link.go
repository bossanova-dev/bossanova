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

// ProofPageLinkKey names one head of a repository's pull request.
type ProofPageLinkKey struct {
	RepoID   string
	PRNumber int
	HeadSHA  string
}

// Key returns the (repository, pull request, head) the link was published for.
func (l ProofPageLink) Key() ProofPageLinkKey {
	return ProofPageLinkKey{RepoID: l.RepoID, PRNumber: l.PRNumber, HeadSHA: l.HeadSHA}
}
