// Package proof holds the `boss proof` subcommands that reach hosted proof
// pages: turning hosting on or off for an organization, and opening a pull
// request's newest proof page with its key. The `proof` root itself, with
// set-secret, lives in the diagnostics group.
package proof

import (
	"context"
	"errors"

	"github.com/recurser/boss/api/cli/cliutil"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// ErrNotLoggedIn is the failure for a caller with no usable cloud login.
var ErrNotLoggedIn = errors.New("proof hosting needs a Bossanova Cloud login: run 'boss login' first")

// HostingClient reads and changes an organization's hosted proof pages
// setting as the signed-in user.
type HostingClient interface {
	cliutil.OrganizationLister
	GetOrganizationProofHosting(ctx context.Context, organizationID string) (*pb.OrganizationProofHosting, error)
	SetOrganizationProofHosting(ctx context.Context, organizationID string, isEnabled bool) (*pb.OrganizationProofHosting, error)
}

// PageLinkClient reads the keyed page URL the local daemon kept for a pull
// request's newest hosted proof page.
type PageLinkClient interface {
	ResolveContext(ctx context.Context, workingDir string) (*pb.ResolveContextResponse, error)
	GetProofPageLink(ctx context.Context, repoID string, prNumber int32) (*pb.GetProofPageLinkResponse, error)
}

// Options supplies the clients and the process boundaries the commands use.
type Options struct {
	HostingClient  func(*cobra.Command) (HostingClient, error)
	PageLinkClient func(*cobra.Command) (PageLinkClient, error)
	// ReadProofNote returns the newest proof page URL in the pull request's
	// proof note, read through gh from the checkout at dir.
	ReadProofNote func(ctx context.Context, dir string, prNumber int) (string, error)
	OpenBrowser   func(url string) error
}

// Group builds the hosted proof page subcommands.
type Group struct{ options Options }

// New returns the group; a nil ReadProofNote reads the note through gh.
func New(options Options) *Group {
	if options.ReadProofNote == nil {
		options.ReadProofNote = readProofNoteWithGH
	}
	return &Group{options: options}
}

// Commands returns the subcommands to attach to the `proof` root.
func (g *Group) Commands() []*cobra.Command {
	return []*cobra.Command{g.hostingCmd(), g.openCmd()}
}
