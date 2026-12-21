package upstream

import (
	"context"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

type vendorCredentialAllowedKey struct{}

// vendorCredentialAllowed reports whether admitVendorCredential let the command
// in this context carry a third-party model key.
func vendorCredentialAllowed(ctx context.Context) bool {
	allowed, _ := ctx.Value(vendorCredentialAllowedKey{}).(bool)
	return allowed
}

// admitVendorCredential is the one place a third-party model key may enter over
// the cloud command path. The key reaches bossd only when it came inside a sealed
// command body, which bosso cannot open, and only while this machine requires
// encryption. Anything else is refused before a handler or the keyring sees it:
// a relay that saw the key in plaintext has already exposed it, so storing it
// would only hide that.
//
// A credential that is not a third-party blob passes unchanged. A refusal is
// the text to answer with, and the context is returned as it came.
func (c *StreamClient) admitVendorCredential(ctx context.Context, credential []byte) (context.Context, string) {
	if !agentcred.DeclaresUpstreamProfile(credential) {
		return ctx, ""
	}
	if sealed, _ := ctx.Value(sealedCommandKey{}).(bool); !sealed {
		return ctx, daemoncaps.UpstreamAddUnsealedText
	}
	if c.cloudControl == nil || !encryptionRequired(c.cloudControl) {
		return ctx, daemoncaps.UpstreamAddNeedsEncryptionText(c.hostname)
	}
	return context.WithValue(ctx, vendorCredentialAllowedKey{}, true), ""
}

// vendorCredentialRefusal is what the command adapters answer a third-party key
// that did not pass admitVendorCredential: a refresh, or an add that reached the
// adapter some other way.
func vendorCredentialRefusal(ctx context.Context, credential []byte) error {
	if agentcred.DeclaresUpstreamProfile(credential) && !vendorCredentialAllowed(ctx) {
		return errUpstreamProfileOverCloud
	}
	return nil
}
