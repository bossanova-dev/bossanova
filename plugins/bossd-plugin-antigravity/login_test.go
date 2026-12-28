package main

import (
	"context"
	"testing"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Proves onboarding-auth.AC552701.
func TestCheckLogin_OnboardingAuth_AC552701(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		want   bossanovav1.AgentLoginStatus
		remedy string
	}{
		"signed in":  {`echo "Signed in as someone@example.com (Google OAuth)."`, bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_IN, ""},
		"signed out": {`echo "Error: not signed in; run 'agy login' to sign in" >&2; exit 1`, bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_LOGGED_OUT, agyLoginRemedy},
		"older agy":  {`echo "Error: unknown flag: --status" >&2; exit 1`, bossanovav1.AgentLoginStatus_AGENT_LOGIN_STATUS_UNKNOWN, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newTestServer(t, WithCommandFactory(fakeAgy(tc.script)))
			got, err := s.CheckLogin(context.Background(), &bossanovav1.CheckLoginRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got.GetStatus() != tc.want || got.GetRemedy() != tc.remedy {
				t.Fatalf("CheckLogin = %v, %q; want %v, %q", got.GetStatus(), got.GetRemedy(), tc.want, tc.remedy)
			}
		})
	}
}
