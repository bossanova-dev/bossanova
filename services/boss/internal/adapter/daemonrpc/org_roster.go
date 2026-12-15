package daemonrpc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

func (c *LocalClient) SignOrganizationRosterEntry(ctx context.Context, raw []byte) (orgroster.Record, error) {
	response, err := c.rpc.SignOrganizationRosterEntry(ctx, connect.NewRequest(&pb.SignOrganizationRosterEntryRequest{UnsignedEntry: raw}))
	if err != nil {
		return orgroster.Record{}, rpcerror.WrapError(err)
	}
	return orgroster.Record{Entry: response.Msg.SignedEntry, Signature: response.Msg.Signature}, nil
}

// TrustOrganizationRosterHead asks the daemon to anchor its own copy of an
// organization roster at head.
func (c *LocalClient) TrustOrganizationRosterHead(ctx context.Context, organizationID string, head [32]byte) (uint64, error) {
	response, err := c.rpc.TrustOrganizationRosterHead(ctx, connect.NewRequest(&pb.TrustOrganizationRosterHeadRequest{OrganizationId: organizationID, EntryHash: head[:]}))
	if err != nil {
		return 0, rpcerror.WrapError(err)
	}
	return response.Msg.GetSeq(), nil
}

func (c *LocalClient) ListOrganizationRosterPins(ctx context.Context, scope string) ([][]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := c.organizationRosterPinDir(scope)
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows [][]byte
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return nil, err
		}
		rows = append(rows, raw)
	}
	return rows, nil
}

func (c *LocalClient) AppendOrganizationRosterPin(ctx context.Context, scope string, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := c.organizationRosterPinDir(scope)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".pin-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(raw); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	hash := sha256.Sum256(raw)
	if err = os.Rename(file.Name(), filepath.Join(dir, hex.EncodeToString(hash[:])+".json")); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	return directory.Sync()
}

func (c *LocalClient) organizationRosterPinDir(scope string) (string, error) {
	base, err := config.DefaultAppDataDir()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(scope))
	return filepath.Join(base, "org-roster-pins", hex.EncodeToString(hash[:])), nil
}
