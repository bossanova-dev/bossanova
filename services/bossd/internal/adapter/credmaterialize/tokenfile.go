package credmaterialize

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
)

// tokenFile is one account's login in the file its agent reads, and rewrites
// when it refreshes the token.
type tokenFile struct {
	provider  string
	accountID string
	path      string
	isValid   func([]byte) bool
}

// readTokenFile reads f, or nothing when it is not a plain file of ours.
func (m *Materializer) readTokenFile(f tokenFile) ([]byte, bool, error) {
	info, err := os.Lstat(f.path)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		m.logger.Warn().Str("path", f.path).
			Str("provider", f.provider).
			Msg("credmaterialize: token is not a regular file; ignoring it")
		return nil, false, nil
	}
	if authFileHasMultipleLinks(f.path, info) {
		m.logger.Warn().Str("path", f.path).
			Str("provider", f.provider).
			Msg("credmaterialize: token has multiple hard links; ignoring it")
		return nil, false, nil
	}
	// #nosec G304 -- reads an account-local token file under lock; internally-derived path
	current, err := os.ReadFile(f.path)
	if err != nil {
		return nil, false, err
	}
	return current, true, nil
}

// reconcileTokenFile keeps a token the agent refreshed since it was last
// written here, unless the stored one was replaced meanwhile.
func (m *Materializer) reconcileTokenFile(ctx context.Context, f tokenFile, stored []byte) ([]byte, bool) {
	lastSum, ok := m.lastAuthWrite(f.path)
	if !ok {
		return nil, false
	}
	if sha256.Sum256(stored) != lastSum {
		// Store was updated externally (e.g. reauth or cloud sync); prefer stored.
		return nil, false
	}
	current, ok, err := m.readTokenFile(f)
	if err != nil || !ok {
		return nil, false
	}
	if sha256.Sum256(current) == lastSum || !f.isValid(current) {
		return nil, false
	}
	if err := m.store.SaveCredential(ctx, f.accountID, current); err != nil {
		m.logger.Warn().Err(err).Str("account_id", f.accountID).
			Msg("credmaterialize: failed to persist refreshed token; using stored copy")
		return nil, false
	}
	return current, true
}

// persistTokenFile returns the PersistBack of a token file: it saves what the
// agent wrote since written, so a refreshed login is not lost with the process.
func (m *Materializer) persistTokenFile(f tokenFile, written [sha256.Size]byte) PersistBack {
	return func(ctx context.Context) error {
		unlock := m.locks.Lock(lockKey(f.provider, f.accountID))
		defer unlock()
		return m.withCredentialLock(f.accountID, func() error {
			current, ok, err := m.readTokenFile(f)
			if err != nil {
				return fmt.Errorf("read %s token at %q for persist-back: %w", f.provider, f.path, err)
			}
			sum := sha256.Sum256(current)
			if !ok || sum == written || !f.isValid(current) {
				return nil
			}
			if err := m.store.SaveCredential(ctx, f.accountID, current); err != nil {
				return fmt.Errorf("save refreshed %s credential: %w", f.provider, err)
			}
			written = sum
			m.recordAuthWrite(f.path, sum)
			return nil
		})
	}
}

func (m *Materializer) withCredentialLock(accountID string, work func() error) error {
	if locker, ok := m.store.(CredentialStoreLocker); ok {
		return locker.WithCredentialLock(accountID, work)
	}
	return work()
}
