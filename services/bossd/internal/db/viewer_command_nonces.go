package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/db/sqlcgen"
)

const viewerCommandNonceSize = 16

type ViewerCommandNonceStore struct{ db *sql.DB }

func NewViewerCommandNonceStore(db *sql.DB) *ViewerCommandNonceStore {
	return &ViewerCommandNonceStore{db: db}
}

func (s *ViewerCommandNonceStore) Record(ctx context.Context, viewerDeviceID string, nonce []byte, expiresAt, now time.Time) (bool, error) {
	if strings.TrimSpace(viewerDeviceID) == "" {
		return false, errors.New("record viewer command nonce: device id is required")
	}
	if len(nonce) != viewerCommandNonceSize {
		return false, errors.New("record viewer command nonce: nonce must contain 16 bytes")
	}
	if expiresAt.IsZero() {
		return false, errors.New("record viewer command nonce: expiry time is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	expiresAt = expiresAt.UTC()

	q := sqlcgen.New(s.db)
	nowFormatted := sqlutil.FormatTime(now)
	if err := q.DeleteExpiredViewerCommandNonces(ctx, nowFormatted); err != nil {
		return false, fmt.Errorf("prune expired viewer command nonces: %w", err)
	}
	rows, err := q.RecordViewerCommandNonce(ctx, sqlcgen.RecordViewerCommandNonceParams{
		ViewerDeviceID: viewerDeviceID,
		Nonce:          nonce,
		ExpiresAt:      sqlutil.FormatTime(expiresAt),
		CreatedAt:      nowFormatted,
	})
	if err != nil {
		return false, fmt.Errorf("record viewer command nonce: %w", err)
	}
	return rows > 0, nil
}
