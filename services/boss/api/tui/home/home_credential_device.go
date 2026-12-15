package home

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const credentialDevicePollInterval = time.Minute

// CredentialDeviceReadinessMsg carries the daemon's machine-wide verdict.
// A failed RPC clears the warning, including Unimplemented from older daemons.
type CredentialDeviceReadinessMsg struct {
	Readiness *pb.CredentialDeviceReadiness
	// Encryption is this machine's encryption readiness; nil when the daemon cannot report it.
	Encryption *pb.GetEncryptionStatusResponse
	Generation uint64
}

func (h *Model) tickCredentialDeviceReadiness() tea.Cmd {
	now := h.currentTime()
	if h.Client == nil || h.credentialDevicePolling || (!h.credentialDevicePolledAt.IsZero() && now.Sub(h.credentialDevicePolledAt) < credentialDevicePollInterval) {
		return nil
	}
	h.credentialDevicePolling = true
	h.credentialDevicePolledAt = now
	client, ctx, generation := h.Client, h.Ctx, h.Generation
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, upgradeCheckTimeout)
		defer cancel()
		result, err := client.GetAgentCredentialDeviceStatus(ctx)
		msg := CredentialDeviceReadinessMsg{Generation: generation}
		if err == nil {
			msg.Readiness = result.GetReadiness()
		}
		if encryption, err := client.GetEncryptionStatus(ctx); err == nil {
			msg.Encryption = encryption
		}
		return msg
	}
}

func (h Model) handleCredentialDeviceReadiness(msg CredentialDeviceReadinessMsg) Model {
	if msg.Generation != h.Generation {
		return h
	}
	h.credentialDevicePolling = false
	h.CredentialDeviceReadiness = msg.Readiness
	h.EncryptionStatus = msg.Encryption
	h.Table.SetHeight(h.TableHeight())
	return h
}

// CredentialDeviceLine keeps remediation tokens intact at the status width floor.
func (h Model) CredentialDeviceLine() string {
	state := h.CredentialDeviceReadiness.GetState()
	switch state {
	case "enrollment_expired", "enrollment_pending", "unenrolled", "revoked", "bootstrap_unpinned":
	default:
		return ""
	}
	lines := []string{
		"Credential sharing is off on this machine:",
		strings.ReplaceAll(state, "_", " ") + ". Synced Codex accounts are paused.",
	}
	for _, step := range h.CredentialDeviceReadiness.GetRemediationSteps() {
		machine := step.GetMachineDaemonId()
		if step.GetIsThisMachine() {
			machine = "this machine"
		} else if machine == "" {
			machine = "an enrolled machine"
		}
		lines = append(lines, "On "+machine+": "+step.GetCommand())
	}
	return h.statusLine(ui.ColorWarning, strings.Join(lines, "\n"))
}

// RetainCredentialDeviceReadiness carries the warning and poll cadence across Home rebuilds.
// In-flight results belong to the old generation; the replacement resumes on its next due poll.
func (h *Model) RetainCredentialDeviceReadiness(previous Model) {
	h.CredentialDeviceReadiness = previous.CredentialDeviceReadiness
	h.EncryptionStatus = previous.EncryptionStatus
	h.credentialDevicePolledAt = previous.credentialDevicePolledAt
}

// maxEncryptionProblemLines caps the footer; boss daemon doctor lists every problem.
const maxEncryptionProblemLines = 3

// EncryptionLine says why sessions leave this machine without their encrypted
// body, each reason with its remedy; empty while encryption is ready.
func (h Model) EncryptionLine() string {
	problems := h.EncryptionStatus.GetProblems()
	if !h.EncryptionStatus.GetIsAvailable() || len(problems) == 0 {
		return ""
	}
	lines := []string{"Encryption isn't ready on this machine; some sessions show only their basics on the web:"}
	for i, problem := range problems {
		if i == maxEncryptionProblemLines {
			lines = append(lines, fmt.Sprintf("%d more: run boss daemon doctor", len(problems)-i))
			break
		}
		subject := problem.GetComponent()
		if problem.GetScopeId() != "" {
			subject += " " + problem.GetScopeId()
		}
		lines = append(lines, subject+": "+problem.GetMessage(), "  "+problem.GetRemedy())
	}
	return h.statusLine(ui.ColorWarning, strings.Join(lines, "\n"))
}

// MachineReadinessLine is every machine-wide warning: credential sharing, then encryption.
func (h Model) MachineReadinessLine() string {
	var lines []string
	for _, line := range []string{h.CredentialDeviceLine(), h.EncryptionLine()} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
