package server

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
)

func TestMergeStrategyToProtoEnum(t *testing.T) {
	cases := []struct {
		in   models.MergeStrategy
		want pb.MergeStrategy
	}{
		{models.MergeStrategyMerge, pb.MergeStrategy_MERGE_STRATEGY_MERGE},
		{models.MergeStrategyRebase, pb.MergeStrategy_MERGE_STRATEGY_REBASE},
		{models.MergeStrategySquash, pb.MergeStrategy_MERGE_STRATEGY_SQUASH},
		{models.MergeStrategy(""), pb.MergeStrategy_MERGE_STRATEGY_MERGE},
		{models.MergeStrategy("bogus"), pb.MergeStrategy_MERGE_STRATEGY_MERGE},
	}
	for _, tc := range cases {
		if got := mergeStrategyToProtoEnum(tc.in); got != tc.want {
			t.Errorf("mergeStrategyToProtoEnum(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestMergeStrategyFromProtoEnum(t *testing.T) {
	cases := []struct {
		in   pb.MergeStrategy
		want models.MergeStrategy
	}{
		{pb.MergeStrategy_MERGE_STRATEGY_MERGE, models.MergeStrategyMerge},
		{pb.MergeStrategy_MERGE_STRATEGY_REBASE, models.MergeStrategyRebase},
		{pb.MergeStrategy_MERGE_STRATEGY_SQUASH, models.MergeStrategySquash},
		{pb.MergeStrategy_MERGE_STRATEGY_UNSPECIFIED, models.MergeStrategyMerge},
	}
	for _, tc := range cases {
		if got := mergeStrategyFromProtoEnum(tc.in); got != tc.want {
			t.Errorf("mergeStrategyFromProtoEnum(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRepoToProto_APIKeyPresenceFlags(t *testing.T) {
	cases := []struct {
		name       string
		linearKey  string
		sentryKey  string
		wantLinear bool
		wantSentry bool
	}{
		{"both keys", "lin_secret", "sntrys_secret", true, true},
		{"linear only", "lin_secret", "", true, false},
		{"sentry only", "", "sntrys_secret", false, true},
		{"neither key", "", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := repoToProto(&models.Repo{
				ID:           "repo-1",
				DisplayName:  "my-app",
				LinearAPIKey: tc.linearKey,
				SentryAPIKey: tc.sentryKey,
			})
			if p.GetHasLinearApiKey() != tc.wantLinear || p.GetHasSentryApiKey() != tc.wantSentry {
				t.Fatalf("flags = (linear=%v, sentry=%v), want (%v, %v)", p.GetHasLinearApiKey(), p.GetHasSentryApiKey(), tc.wantLinear, tc.wantSentry)
			}
			if p.GetLinearApiKey() != tc.linearKey || p.GetSentryApiKey() != tc.sentryKey {
				t.Fatalf("raw keys = (linear=%q, sentry=%q), want (%q, %q)", p.GetLinearApiKey(), p.GetSentryApiKey(), tc.linearKey, tc.sentryKey)
			}
		})
	}
}
