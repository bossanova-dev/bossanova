package domain

import "github.com/recurser/bossalib/models"

// ArchivedSubSessions is Count merged, archived sessions that share one set of
// parent sources. Like carries those sources and the repo, and nothing else.
type ArchivedSubSessions struct {
	Like  *models.Session
	Count int
}
