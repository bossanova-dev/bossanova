package projectconfig

import (
	"slices"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestWebhookContentModeValidation(t *testing.T) {
	validCases := []struct {
		name string
		json string
	}{
		{"omitted defaults to metadata", `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"]}]}`},
		{"explicit metadata", `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "metadata"}]}`},
		{"explicit full", `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full"}]}`},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := cloudConfig(t, tc.json)
			if err := Validate(cfg); err != nil {
				t.Fatalf("Validate(%s) = %v, want nil", tc.name, err)
			}
		})
	}

	invalidCases := []struct {
		name  string
		value string
	}{
		{"empty string", ""},
		{"unknown value", "verbose"},
		{"uppercase", "FULL"},
	}
	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			raw := `{"version":1,"project":"proj","repo":{"originUrl":"https://github.com/a/b"},"cloud":{"webhooks":[{"url":"https://hooks.example.com/a","eventTypes":["session.merged"],"contentMode":` + `"` + tc.value + `"` + `}]}}`
			cfg, _, err := Decode([]byte(raw))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			err = Validate(cfg)
			if err == nil || !strings.Contains(err.Error(), "cloud.webhooks[0].contentMode") {
				t.Fatalf("Validate(%q) = %v, want error naming cloud.webhooks[0].contentMode", tc.value, err)
			}
		})
	}
}

func TestWebhookContentModeExport(t *testing.T) {
	meta, warnings := ExportWebhook(&pb.SessionWebhook{
		Url:         "https://hooks.example.com/a",
		EventTypes:  []string{"session.merged"},
		IsEnabled:   true,
		ContentMode: pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA,
	})
	if len(warnings) != 0 || meta.ContentMode != nil {
		t.Fatalf("export metadata: contentMode=%v warnings=%v, want nil and no warnings", meta.ContentMode, warnings)
	}

	full, warnings := ExportWebhook(&pb.SessionWebhook{
		Url:         "https://hooks.example.com/a",
		EventTypes:  []string{"session.merged"},
		IsEnabled:   true,
		ContentMode: pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL,
	})
	if len(warnings) != 0 || full.ContentMode == nil || *full.ContentMode != WebhookContentModeFull {
		t.Fatalf("export full: contentMode=%v warnings=%v, want %q", full.ContentMode, warnings, WebhookContentModeFull)
	}
}

func TestWebhookContentModePlanAndApply(t *testing.T) {
	mint := CloudOptions{CanMintSecrets: true}

	t.Run("create full webhook warns on plan and apply and converges", func(t *testing.T) {
		f := &fakeCloud{}
		cfg := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full"}]}`)
		p, res, err := applyCloud(t, cfg, f, mint)
		if err != nil {
			t.Fatalf("apply: %v", err)
		}
		if !slices.ContainsFunc(p.Warnings, func(w string) bool {
			return strings.Contains(w, "session titles") && strings.Contains(w, "branch names")
		}) {
			t.Errorf("plan warnings = %v, want full content warning", p.Warnings)
		}
		if !slices.ContainsFunc(res.Warnings, func(w string) bool {
			return strings.Contains(w, "session titles") && strings.Contains(w, "branch names")
		}) {
			t.Errorf("apply warnings = %v, want full content warning", res.Warnings)
		}
		if !strings.Contains(res.Text(), "warning: webhook https://hooks.example.com:") {
			t.Errorf("apply text = %q, want warning line", res.Text())
		}
		if len(f.webhooks) != 1 || f.webhooks[0].GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Fatalf("stored webhooks = %v, want FULL content mode", f.webhooks)
		}
		again := planOf(t, cfg, f, mint)
		if !again.Converged() || again.HasWrites() {
			t.Fatalf("re-plan did not converge:\n%s", again.Text())
		}
	})

	t.Run("update from metadata to full warns, requires confirmation, and applies", func(t *testing.T) {
		f := &fakeCloud{webhooks: []*pb.SessionWebhook{liveWebhook("https://hooks.example.com/a", cloudMarker)}}
		cfg := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full"}]}`)
		p, res, err := applyCloud(t, cfg, f, mint)
		if err != nil {
			t.Fatalf("apply: %v", err)
		}
		ch := changeOf(t, p, ResourceWebhook, "https://hooks.example.com/a", ActionUpdate)
		if !ch.NeedsConfirmation {
			t.Error("updating to full content mode must require confirmation")
		}
		if !slices.Contains(ch.Fields, FieldDiff{Field: "contentMode", Old: "metadata", New: "full"}) {
			t.Errorf("diff fields = %+v, want contentMode metadata -> full", ch.Fields)
		}
		if !slices.ContainsFunc(p.Warnings, func(w string) bool { return strings.Contains(w, "encrypted setup") }) {
			t.Errorf("plan warnings = %v, want full content warning", p.Warnings)
		}
		if !slices.ContainsFunc(res.Warnings, func(w string) bool { return strings.Contains(w, "encrypted setup") }) {
			t.Errorf("apply warnings = %v, want full content warning", res.Warnings)
		}
		if f.webhooks[0].GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL {
			t.Errorf("updated content_mode = %v, want FULL", f.webhooks[0].GetContentMode())
		}

		cfgMeta := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"]}]}`)
		pMeta, resMeta, err := applyCloud(t, cfgMeta, f, mint)
		if err != nil {
			t.Fatalf("apply back to metadata: %v", err)
		}
		if len(pMeta.Warnings) != 0 || len(resMeta.Warnings) != 0 {
			t.Errorf("unexpected warnings switching back to metadata: plan=%v apply=%v", pMeta.Warnings, resMeta.Warnings)
		}
		if f.webhooks[0].GetContentMode() != pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_METADATA {
			t.Errorf("reverted content_mode = %v, want METADATA", f.webhooks[0].GetContentMode())
		}
	})

	t.Run("RefuseFullWebhookContent skips create and update to full", func(t *testing.T) {
		opts := CloudOptions{CanMintSecrets: true, RefuseFullWebhookContent: true}

		cfg := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full"}]}`)
		pCreate := planOf(t, cfg, &fakeCloud{}, opts)
		chCreate := changeOf(t, pCreate, ResourceWebhook, "https://hooks.example.com/a", ActionSkip)
		if chCreate.Reason != ReasonFullContentViaCLI || pCreate.HasWrites() {
			t.Errorf("create skip = %+v, hasWrites=%v", chCreate, pCreate.HasWrites())
		}

		f := &fakeCloud{webhooks: []*pb.SessionWebhook{liveWebhook("https://hooks.example.com/a", cloudMarker)}}
		pUpdate := planOf(t, cfg, f, opts)
		chUpdate := changeOf(t, pUpdate, ResourceWebhook, "https://hooks.example.com/a", ActionSkip)
		if chUpdate.Reason != ReasonFullContentViaCLI || pUpdate.HasWrites() {
			t.Errorf("update skip = %+v, hasWrites=%v", chUpdate, pUpdate.HasWrites())
		}

		// Re-enabling a disabled live FULL webhook must also be refused via MCP.
		disabledFull := liveWebhook("https://hooks.example.com/a", cloudMarker)
		disabledFull.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL
		disabledFull.IsEnabled = false
		cfgReenable := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full", "enabled": true}]}`)
		pReenable := planOf(t, cfgReenable, &fakeCloud{webhooks: []*pb.SessionWebhook{disabledFull}}, opts)
		chReenable := changeOf(t, pReenable, ResourceWebhook, "https://hooks.example.com/a", ActionSkip)
		if chReenable.Reason != ReasonFullContentViaCLI || pReenable.HasWrites() {
			t.Errorf("re-enable full skip = %+v, hasWrites=%v", chReenable, pReenable.HasWrites())
		}

		// Modifying eventTypes on an existing FULL webhook must also be refused via MCP.
		enabledFull := liveWebhook("https://hooks.example.com/a", cloudMarker)
		enabledFull.ContentMode = pb.SessionWebhookContentMode_SESSION_WEBHOOK_CONTENT_MODE_FULL
		cfgWiden := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged", "session.passing"], "contentMode": "full"}]}`)
		pWiden := planOf(t, cfgWiden, &fakeCloud{webhooks: []*pb.SessionWebhook{enabledFull}}, opts)
		chWiden := changeOf(t, pWiden, ResourceWebhook, "https://hooks.example.com/a", ActionSkip)
		if chWiden.Reason != ReasonFullContentViaCLI || pWiden.HasWrites() {
			t.Errorf("widen full skip = %+v, hasWrites=%v", chWiden, pWiden.HasWrites())
		}

		// Disabling an enabled live FULL webhook alone is allowed via MCP.
		cfgDisable := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "full", "enabled": false}]}`)
		pDisable := planOf(t, cfgDisable, &fakeCloud{webhooks: []*pb.SessionWebhook{enabledFull}}, opts)
		changeOf(t, pDisable, ResourceWebhook, "https://hooks.example.com/a", ActionUpdate)
		if !pDisable.HasWrites() {
			t.Error("disabling an enabled full webhook should be allowed")
		}

		// Downgrading a live FULL webhook to metadata is allowed via MCP.
		cfgDowngrade := cloudConfig(t, `{"webhooks": [{"url": "https://hooks.example.com/a", "eventTypes": ["session.merged"], "contentMode": "metadata", "enabled": true}]}`)
		pDowngrade := planOf(t, cfgDowngrade, &fakeCloud{webhooks: []*pb.SessionWebhook{disabledFull}}, opts)
		changeOf(t, pDowngrade, ResourceWebhook, "https://hooks.example.com/a", ActionUpdate)
		if !pDowngrade.HasWrites() {
			t.Error("downgrading a full webhook to metadata should be allowed")
		}
	})
}
