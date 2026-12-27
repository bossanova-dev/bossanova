package upstream

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/rs/zerolog"
)

// CloudControlPolicy supplies the machine's local cloud command authority.
// A missing policy always means read-only.
type CloudControlPolicy interface {
	Mode() config.CloudControlMode
	RepoMode(context.Context, string) (config.CloudControlMode, config.CloudControlSource)
	// TerminalPolicy is one terminal decision for the repo: its mode and
	// whether encryption is required on this machine, from one settings read.
	TerminalPolicy(context.Context, string) (config.CloudControlMode, bool)
	// EncryptionRequired reports whether encryption keys are required for cloud
	// access to this machine. A nil policy or unreadable settings file fails
	// closed to true.
	EncryptionRequired() bool
}

// RepoIdentities supplies identities verified using local credentials.
type RepoIdentities interface {
	Identity(context.Context, string) (config.RepoIdentity, error)
}

type lastVerifiedRepoIdentities interface {
	// LastVerifiedIdentity is only used for idle local-policy matching.
	// Content-bearing decisions continue to call Identity.
	LastVerifiedIdentity(context.Context, string) (config.RepoIdentity, error)
}

// LocalCloudControlPolicy reads the operator-owned settings file.
type LocalCloudControlPolicy struct {
	logger         zerolog.Logger
	RepoIdentities RepoIdentities
	grantOnce      sync.Once
	unknownOnce    sync.Once
	unreadableOnce sync.Once
}

// NewCloudControlPolicy reads settings afresh for each decision, so a local
// operator can grant or revoke control without restarting bossd.
func NewCloudControlPolicy(logger zerolog.Logger) *LocalCloudControlPolicy {
	return &LocalCloudControlPolicy{logger: logger}
}

func (p *LocalCloudControlPolicy) settings() (config.Settings, error) {
	settings, err := config.Load()
	if err != nil {
		p.unreadableOnce.Do(func() { p.logger.Warn().Msg("cloud control settings unreadable; using read-only") })
		return settings, err
	}
	raw := strings.TrimSpace(settings.CloudControl)
	if raw != "" && raw != "full" && raw != "read-only" && raw != "private" && raw != "signed" {
		p.unknownOnce.Do(func() { p.logger.Warn().Msg("unknown cloud control setting; using read-only") })
	}
	for _, grant := range settings.CloudControlRepos {
		if grant.Mode != "full" && grant.Mode != "read-only" && grant.Mode != "private" && grant.Mode != "signed" {
			p.grantOnce.Do(func() { p.logger.Warn().Msg("unparseable cloud control repo grant; using restrictive fallback") })
		}
	}
	return settings, nil
}

func (p *LocalCloudControlPolicy) Mode() config.CloudControlMode {
	settings, err := p.settings()
	if err != nil {
		return config.CloudControlReadOnly
	}
	return config.MachineCloudControl(settings)
}

// EncryptionRequired reads settings.json afresh and resolves the per-machine
// encryption-required switch. An unreadable file fails closed to true.
func (p *LocalCloudControlPolicy) EncryptionRequired() bool {
	settings, err := p.settings()
	if err != nil {
		return true
	}
	return config.ResolveEncryptionRequired(settings)
}

// identityLookup is the verified identity reader, or nil without one.
type identityLookup func(context.Context, string) (config.RepoIdentity, error)

func (p *LocalCloudControlPolicy) RepoMode(ctx context.Context, repoID string) (config.CloudControlMode, config.CloudControlSource) {
	settings, err := p.settings()
	if err != nil {
		return config.CloudControlReadOnly, config.CloudControlSourceDefault
	}
	return repoCloudControl(ctx, settings, repoID, p.verifiedLookup())
}

// verifiableHost is the only host whose repository identities can be verified.
const verifiableHost = "github.com"

var errRepoModeUndecided = errors.New("the repository's identity could not be verified")

// DecidedRepoMode is RepoMode for a caller that acts on a refusal for good. It
// answers an error, instead of the restrictive fallback, when a read that
// failed could have changed a refusal into full control.
func (p *LocalCloudControlPolicy) DecidedRepoMode(ctx context.Context, repoID string) (config.CloudControlMode, error) {
	settings, err := p.settings()
	if err != nil {
		return config.CloudControlReadOnly, fmt.Errorf("read cloud control settings: %w", err)
	}
	var id config.RepoIdentity
	if lookup := p.verifiedLookup(); lookup != nil && len(settings.CloudControlRepos) > 0 {
		if id, err = lookup(ctx, repoID); err != nil {
			return config.CloudControlReadOnly, fmt.Errorf("look up repository identity: %w", err)
		}
	}
	mode, _ := config.ResolveRepoCloudControl(settings, id)
	if mode == config.CloudControlFull || id.IsIDVerified || id.Host != verifiableHost {
		return mode, nil
	}
	for _, grant := range settings.CloudControlRepos {
		verified := id
		verified.ProviderRepoID, verified.IsIDVerified = grant.RepoID, true
		if granted, _ := config.ResolveRepoCloudControl(settings, verified); grant.RepoID > 0 && granted == config.CloudControlFull {
			return mode, errRepoModeUndecided
		}
	}
	return mode, nil
}

// TerminalPolicy reads settings.json once for one attach decision. An
// unreadable file fails closed: read-only and encryption required.
func (p *LocalCloudControlPolicy) TerminalPolicy(ctx context.Context, repoID string) (config.CloudControlMode, bool) {
	return p.terminalPolicy(ctx, repoID, p.verifiedLookup())
}

// idleTerminalPolicy is TerminalPolicy for the idle recheck, which matches
// the last verified identity instead of verifying again.
func (p *LocalCloudControlPolicy) idleTerminalPolicy(ctx context.Context, repoID string) (config.CloudControlMode, bool) {
	var lookup identityLookup
	if identities, ok := p.RepoIdentities.(lastVerifiedRepoIdentities); ok {
		lookup = identities.LastVerifiedIdentity
	}
	return p.terminalPolicy(ctx, repoID, lookup)
}

func (p *LocalCloudControlPolicy) verifiedLookup() identityLookup {
	if p.RepoIdentities == nil {
		return nil
	}
	return p.RepoIdentities.Identity
}

func (p *LocalCloudControlPolicy) terminalPolicy(ctx context.Context, repoID string, lookup identityLookup) (config.CloudControlMode, bool) {
	settings, err := p.settings()
	if err != nil {
		return config.CloudControlReadOnly, true
	}
	mode, _ := repoCloudControl(ctx, settings, repoID, lookup)
	return mode, config.ResolveEncryptionRequired(settings)
}

func repoCloudControl(ctx context.Context, settings config.Settings, repoID string, lookup identityLookup) (config.CloudControlMode, config.CloudControlSource) {
	var id config.RepoIdentity
	if len(settings.CloudControlRepos) > 0 && lookup != nil {
		verified, err := lookup(ctx, repoID)
		if err == nil {
			id = verified
		}
	}
	return config.ResolveRepoCloudControl(settings, id)
}

func cloudControlMode(policy CloudControlPolicy) config.CloudControlMode {
	if policy != nil {
		return config.ResolveCloudControl(string(policy.Mode()))
	}
	return config.CloudControlReadOnly
}

func cloudControlProto(policy CloudControlPolicy) pb.CloudControl {
	return targetModeProto(cloudControlMode(policy), encryptionRequired(policy))
}

func encryptionRequired(policy CloudControlPolicy) bool {
	if policy != nil {
		return policy.EncryptionRequired()
	}
	return true
}

func (c *StreamClient) cloudControlCommandRefusal(mode pb.CloudControl, cmd *pb.OrchestratorCommand) string {
	if mode == pb.CloudControl_CLOUD_CONTROL_SIGNED {
		return daemoncaps.DeviceVerificationRequiredText(c.hostname)
	}
	access, classified := daemoncaps.OrchestratorCommandAccess(cmd)
	if mode == pb.CloudControl_CLOUD_CONTROL_PRIVATE && classified && access == daemoncaps.AccessObserve && daemoncaps.OrchestratorCommandCarriesContent(cmd) {
		return daemoncaps.CloudControlPrivateText(c.hostname)
	}
	return c.cloudControlRefusal()
}

func (c *StreamClient) cloudControlRefusal() string {
	return daemoncaps.CloudControlDisabledText(c.hostname)
}

// UnscopedMode protects cross-repository content even for a restrictive grant
// whose checkout is currently unregistered or unavailable.
func (p *LocalCloudControlPolicy) UnscopedMode() config.CloudControlMode {
	settings, err := p.settings()
	if err != nil {
		return config.CloudControlReadOnly
	}
	mode := config.MachineCloudControl(settings)
	for _, grant := range settings.CloudControlRepos {
		grantMode := config.ResolveCloudControl(grant.Mode)
		if grant.Mode != string(grantMode) {
			grantMode = config.CloudControlReadOnly
		}
		mode = restrictiveMode(mode, grantMode)
	}
	return mode
}
