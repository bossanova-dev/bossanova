package config

import (
	"fmt"
	"strings"
)

// FullCloudControlWarning explains the machine authority Full access conveys.
const FullCloudControlWarning = "Anyone who can sign in as you can drive agents here. A repo with Full access can run commands as you, so it can reach every other repo on this computer."

// SetRepoCloudControl replaces a registered repo's local grants. Callers obtain
// identity from the local daemon, never from a cloud-provided repository label.
func SetRepoCloudControl(s *Settings, id RepoIdentity, mode string) error {
	if mode == "signed" {
		mode = string(CloudControlFull)
	}
	if mode != "default" && mode != "private" && mode != "read-only" && mode != "full" {
		return fmt.Errorf("cloud control must be default, private, read-only or full")
	}
	if mode == "full" && id.Host == "github.com" && !id.IsIDVerified {
		return fmt.Errorf("can't verify this repo's identity with GitHub; try again")
	}
	grants := make([]CloudControlRepoGrant, 0, len(s.CloudControlRepos)+1)
	for _, g := range s.CloudControlRepos {
		if replacesRepoGrant(g, id) {
			continue
		}
		grants = append(grants, g)
	}
	if mode != "default" {
		repoID := int64(0)
		if id.IsIDVerified {
			repoID = id.ProviderRepoID
		}
		grants = append(grants, CloudControlRepoGrant{Host: id.Host, RepoID: repoID, Name: id.Name, Checkout: id.LocalPath, Mode: mode})
	}
	s.CloudControlRepos = grants
	return nil
}

// RepoCloudControlChoice reports the stored grant mode an edit of this repo starts
// from: the strict grant the resolver applies, else the grant SetRepoCloudControl
// would replace, else "default".
func RepoCloudControlChoice(s Settings, id RepoIdentity) string {
	var mode CloudControlMode
	for _, g := range s.CloudControlRepos {
		if isStrictRepoGrant(g, id) {
			if mode == "" {
				mode = grantCloudControl(g.Mode)
			} else {
				mode = restrictCloudControl(mode, grantCloudControl(g.Mode))
			}
		}
	}
	if mode != "" {
		return string(mode)
	}
	for _, g := range s.CloudControlRepos {
		if replacesRepoGrant(g, id) {
			return g.Mode
		}
	}
	return "default"
}

func replacesRepoGrant(g CloudControlRepoGrant, id RepoIdentity) bool {
	// A bound grant belongs to its checkout; provider identity may be shared by clones.
	return sameCheckout(g.Checkout, id.LocalPath) || (g.Checkout == "" && grantMatchesRepo(g, id))
}

func grantMatchesRepo(g CloudControlRepoGrant, id RepoIdentity) bool {
	return sameCheckout(g.Checkout, id.LocalPath) || (g.Host == id.Host && ((g.Name != "" && strings.EqualFold(g.Name, id.Name)) || (g.RepoID > 0 && id.IsIDVerified && g.RepoID == id.ProviderRepoID)))
}

// HasUnverifiedRepoGrant flags loose grants even when they do not lower the
// effective mode, so the operator can repair stale identity bindings.
func HasUnverifiedRepoGrant(s Settings, id RepoIdentity) bool {
	return len(UnverifiedRepoGrants(s, id)) > 0
}

// UnverifiedRepoGrants returns the grants that match id only loosely: bound to
// another checkout, host or provider identity, or holding an unknown mode.
func UnverifiedRepoGrants(s Settings, id RepoIdentity) []CloudControlRepoGrant {
	var loose []CloudControlRepoGrant
	for _, g := range s.CloudControlRepos {
		if !grantMatchesRepo(g, id) {
			continue
		}
		providerMatches := g.RepoID > 0 && id.IsIDVerified && g.RepoID == id.ProviderRepoID
		noProvider := g.RepoID == 0 && id.ProviderRepoID == 0 && id.Host != "github.com"
		if g.Host != id.Host || !sameCheckout(g.Checkout, id.LocalPath) || !providerMatches && !noProvider || !isValidGrantMode(g.Mode) {
			loose = append(loose, g)
		}
	}
	return loose
}

// GrantMode is the mode a grant applies; an unknown stored mode narrows to read-only.
func (g CloudControlRepoGrant) GrantMode() CloudControlMode { return grantCloudControl(g.Mode) }

// SuggestReadOnlyRepo reports whether View only would narrow a public GitHub
// repo that still follows this computer. A repo with its own setting, a
// setting saved for another copy, or an effective level at or below View only
// is never suggested, so acting on the suggestion can only lower access.
func SuggestReadOnlyRepo(s Settings, id RepoIdentity) bool {
	if id.Host != "github.com" || !id.IsIDVerified || id.Visibility != "public" {
		return false
	}
	if RepoCloudControlChoice(s, id) != "default" || HasUnverifiedRepoGrant(s, id) {
		return false
	}
	mode, _ := ResolveRepoCloudControl(s, id)
	return restrictCloudControl(mode, CloudControlReadOnly) != mode
}

// NarrowestGrantMode is the least access any of grants applies, so a grant
// saved with it in place of all of them never widens the repo. ok is false
// for no grants.
func NarrowestGrantMode(grants []CloudControlRepoGrant) (mode CloudControlMode, ok bool) {
	for i, g := range grants {
		if i == 0 {
			mode = g.GrantMode()
			continue
		}
		mode = restrictCloudControl(mode, g.GrantMode())
	}
	return mode, len(grants) > 0
}
