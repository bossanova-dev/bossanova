package domain

import "testing"

// The titles are ones agents wrote.
func TestNeedsOpenPR_HumanTasks_AC568703(t *testing.T) {
	for title, want := range map[string]bool{
		"Review and approve PR #5680 (verify held it: UI behaviour unproven)": true,
		"Approve or send back PR #5680":                                       true,
		"Merge PR 5680?":                                                      true,
		"Mark PR 5680 ready for review if it is still a draft":                true,
		"PR #5680 (verify held it): mark it ready for review":                 true,
		"PR #5680: approve or merge it?":                                      true,

		"Review PR #5680: should I delete the old S3 bucket?":                      false,
		"Review PR #5680. Add the STRIPE_WEBHOOK_SECRET in the Stripe dashboard":   false,
		"PR #5680 is parked: add the OAuth secret to Doppler":                      false,
		"PR #5680 failed verify: the CI token has expired, renew it":               false,
		"Review and merge PR #5680 (refresh Auth0 token handling): parked for you": false,
		"Review PR #5680 (and rotate the token it printed)":                        false,
		"Merge PR #5680 (should I delete the old bucket?)":                         false,
		"Merge PR #5680 (add the Doppler secret first)":                            false,
		"Approve PR #5680 (needs your Stripe key)":                                 false,
		"Approve reverting PR #5680":                                               false,
		"Review merged PR #5680":                                                   false,
		"Review and merge homebrew-tap PR #5680":                                   false,
		"Review and approve PR #56800":                                             false,
		"PR #5680 merged without a verify pass: file a follow-up for the gap?":     false,
		"Store the API key before the next install (PR #5680 is merged)":           false,
		"Rotate the token PR #5680 printed in its log":                             false,
		"OK to list and delete old CI artifacts?":                                  false,
		"Stack #2750 on #2739 as Bossanova asked, or leave it on its own review?":  false,
		"Once PR #5680 merges, approve the prod migration":                         false,
		"Verify on your phone that the fix in #5680 works":                         false,
		"Check the production dashboard now that #5680 shipped":                    false,
		"PR #5680 added a fixture: may I delete the old one?":                      false,
		"PR #5680: turn the ls-content-ingest cron back on?":                       false,
		"PR #5680: review the numbers it writes to the dashboard":                  false,
		"Check PR #5680: may I drop the legacy users table?":                       false,
		"Check PR #5680, and add the DNS record it needs":                          false,
		"Review PR #5680, and add the DNS record it needs":                         false,
		"PR #5680: can you run the smoke check?":                                   false,
		"PR #5680: the Stripe webhook needs your approval in their dashboard":      false,
		"Approve PR #5680's migration run":                                         false,
		"PR #5680 (claws): does the account on delta have a Claude Code login?":    false,
	} {
		if got := NeedsOpenPR(title, 5680); got != want {
			t.Errorf("NeedsOpenPR(%q) = %v, want %v", title, got, want)
		}
	}
}
