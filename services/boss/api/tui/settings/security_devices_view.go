package settings

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
)

func (m SecurityModel) deviceValue(row deviceRow) string {
	if row.join == nil {
		value := ui.StyleStatusSuccess.Render("●") + " Approved"
		if row.kind == deviceroster.DeviceKindHostedService {
			return value + " · " + deviceroster.HostedServiceListLabel
		}
		return value
	}
	value := ui.StyleStatusWarning.Render("●") + " Asking to join"
	if row.kind == deviceroster.DeviceKindHostedService {
		value += " · " + deviceroster.HostedServiceListLabel
	}
	return value + " · expires in " + ui.JoinCountdown(row.join, time.Now())
}

// devicesSection is the overview's Devices heading, its explainer and either
// the rendered rows or the line saying why there are none.
func (m SecurityModel) devicesSection(rows string) string {
	if m.devicesStatus == devicesHidden {
		return ""
	}
	var b strings.Builder
	if m.ownFingerprint != "" {
		// Apart from the devices, whose names the cloud chooses and could make look like this.
		b.WriteString("\n")
		b.WriteString(securityHeading.Render("This computer"))
		b.WriteString("\n")
		b.WriteString(faintLine(2, "Compare its fingerprint when another device asks you to confirm this computer."))
		b.WriteString(faintLine(4, "Fingerprint: "+m.ownFingerprint))
	}
	b.WriteString("\n")
	b.WriteString(securityHeading.Render("Devices"))
	b.WriteString("\n")
	b.WriteString(faintLine(2, "Browsers and computers that can open your encrypted sessions."))
	switch m.devicesStatus {
	case devicesLoading:
		b.WriteString(faintLine(4, "Loading devices…"))
	case devicesNeedCloud:
		b.WriteString(faintLine(4, "Devices need Bossanova Cloud. Sign in to approve browsers."))
	case devicesFailed:
		b.WriteString(ui.RenderError(ui.RPCErrorMessage(m.devicesErr), m.width))
		b.WriteString("\n")
	default:
		if m.resetNotice != "" {
			b.WriteString(lipgloss.NewStyle().PaddingLeft(4).Render(m.block().Render(ui.StyleStatusWarning.Render("⚠ ") + m.resetNotice)))
			b.WriteString("\n")
		}
		if rows == "" {
			b.WriteString(faintLine(4, "No approved devices yet."))
		}
		b.WriteString(rows)
	}
	if m.notice != "" {
		b.WriteString(faintLine(4, m.notice))
	}
	return b.String()
}

func (m SecurityModel) approveView() string {
	a := m.approval
	var b strings.Builder
	b.WriteString(ui.StyleTitle.Render("Approve " + a.name + "?"))
	b.WriteString("\n\n")
	lead := "A browser signed in as you wants to open your encrypted sessions."
	if a.kind == deviceroster.DeviceKindHostedService {
		lead = deviceroster.HostedServiceListLabel + "."
	}
	meta := []string{lead}
	if who := ui.FormatJoinRequester(a.join); who != "" {
		meta = append(meta, "Who: "+who)
	}
	meta = append(meta, "Where: "+ui.FormatJoinLocationWithPrefix(a.join.GetRequesterLocation()))
	if a.join.GetIsOtherUser() {
		meta = append(meta, ui.FormatJoinOwnerNote(""))
	}
	meta = append(meta, "Expires in "+ui.JoinCountdown(a.join, time.Now()))
	b.WriteString(m.block().Render(strings.Join(meta, "\n")))
	b.WriteString("\n\n")

	switch a.phase {
	case approvalWaiting:
		b.WriteString(m.block().Render(ui.StyleSubtle.Render("Waiting for the browser to respond. Keep its Approve this browser page open…")))
		b.WriteString("\n")
		b.WriteString(ui.ActionBarWidth(m.width, []string{"[esc] decide later"}))
		return b.String()
	case approvalFailed:
		b.WriteString(ui.RenderError(ui.RPCErrorMessage(a.err), m.width))
		b.WriteString("\n")
		b.WriteString(ui.ActionBarWidth(m.width, []string{"[esc] back"}))
		return b.String()
	default: // the code is shown while comparing and confirming
	}

	if a.kind == deviceroster.DeviceKindHostedService {
		if payload, err := deviceroster.DecodeJoinPayload(a.join.GetRequesterPayload()); err == nil {
			if fp, err := deviceroster.Fingerprint(payload.SigningPub, payload.SealingPub); err == nil {
				b.WriteString(m.block().Render("Fingerprint: " + fp))
				b.WriteString("\n\n")
			}
		}
		if reqID := a.join.GetId(); isSafeShellRequestID(reqID) {
			b.WriteString(m.block().Render("Hosted services must be verified out of band using the payload shown by the service:\n  boss devices approve " + reqID + " --scan <payload>"))
		} else {
			b.WriteString(m.block().Render("Hosted services must be verified out of band using the approval command shown by the service."))
		}
		b.WriteString("\n\n")
	} else {
		b.WriteString(m.block().Render("Check that browser shows this code:"))
		b.WriteString("\n\n")
		b.WriteString(lipgloss.NewStyle().PaddingLeft(8).Render(ui.StyleEmphasis.Render(ui.FormatJoinCode(a.code))))
		b.WriteString("\n\n")
		b.WriteString(m.block().Render("Approve only if the codes match exactly. If they don't, someone else made this request. Deny it."))
		b.WriteString("\n\n")
	}
	if a.phase == approvalConfirming {
		b.WriteString(m.block().Render(ui.StyleSubtle.Render("Approving…")))
		b.WriteString("\n")
		return b.String()
	}
	options := [approveOptionCount]string{
		approveCodesMatch:  "The codes match, approve",
		approveDeny:        "Deny",
		approveDecideLater: "Decide later",
	}
	start := 0
	if a.kind == deviceroster.DeviceKindHostedService {
		start = int(approveDeny)
	}
	for i := start; i < len(options); i++ {
		option := options[i]
		line := "  " + option
		if i == a.cursor {
			line = ui.StyleSelected.Render(ui.CursorChevron + " " + option)
		}
		b.WriteString(securityText.Render(line))
		b.WriteString("\n")
	}
	b.WriteString(ui.ActionBarWidth(m.width, []string{"[enter] choose", "[esc] decide later"}))
	return b.String()
}

func isSafeShellRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}
