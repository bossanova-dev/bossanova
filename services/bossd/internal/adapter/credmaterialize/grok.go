package credmaterialize

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/recurser/bossalib/agentcred"
)

const (
	providerGrok     = "grok"
	grokAuthFileName = "auth.json"
	grokAuthPathEnv  = "GROK_AUTH_PATH"
)

func (m *Materializer) grokAccountDir(accountID string) string {
	return filepath.Join(m.accountsRoot(), providerGrok, accountID)
}

// MaterializeGrok writes the account's login to a file of its own and points
// GROK_AUTH_PATH at it. Grok keeps everything else in its usual home folder, so
// accounts share sessions, folder trust and MCP servers, and a chat can carry on
// under another account. Grok prefers this login over an ambient XAI_API_KEY.
func (m *Materializer) MaterializeGrok(ctx context.Context, accountID string) (Materialized, PersistBack, error) {
	if err := validateAccountID(accountID); err != nil {
		return Materialized{}, nil, err
	}
	unlock := m.locks.Lock(lockKey(providerGrok, accountID))
	defer unlock()

	dir := m.grokAccountDir(accountID)
	f := tokenFile{
		provider: providerGrok, accountID: accountID, path: filepath.Join(dir, grokAuthFileName),
		isValid: func(blob []byte) bool { _, err := agentcred.ParseGrokAuth(blob); return err == nil },
	}
	var written [sha256.Size]byte
	err := m.withCredentialLock(accountID, func() error {
		blob, err := m.store.LoadCredential(ctx, accountID)
		if err != nil {
			return fmt.Errorf("load grok credential for %q: %w", accountID, err)
		}
		if !f.isValid(blob) {
			return fmt.Errorf("invalid grok credential for %q", accountID)
		}
		if err := m.privateDirs(filepath.Dir(dir), dir); err != nil {
			return err
		}
		if refreshed, ok := m.reconcileTokenFile(ctx, f, blob); ok {
			blob = refreshed
		}
		if err := atomicWriteFile(f.path, blob); err != nil {
			return fmt.Errorf("write grok auth file: %w", err)
		}
		written = sha256.Sum256(blob)
		m.recordAuthWrite(f.path, written)
		return nil
	})
	if err != nil {
		return Materialized{}, nil, err
	}
	return Materialized{Env: map[string]string{grokAuthPathEnv: f.path}, HomeDir: dir}, m.persistTokenFile(f, written), nil
}

// privateDirs creates the account folders under the accounts root, parent
// first, readable by this user alone.
func (m *Materializer) privateDirs(dirs ...string) error {
	chain := append([]string{m.accountsRoot()}, dirs...)
	if err := m.assertNoSymlinkChain(append([]string{m.baseDir}, chain...)...); err != nil {
		return err
	}
	if err := os.MkdirAll(chain[len(chain)-1], 0o700); err != nil {
		return fmt.Errorf("create account dir: %w", err)
	}
	for _, dir := range chain {
		// #nosec G302 -- 0700 is the tightest usable mode for a credential directory
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("enforce 0700 on account dir %q: %w", dir, err)
		}
	}
	m.writeCacheDirTag()
	return nil
}
