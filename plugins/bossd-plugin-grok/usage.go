package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// usageProbeTimeout stays under bossd's 30-second plugin RPC budget.
const usageProbeTimeout = 20 * time.Second

const usageWarningUtil = 0.8

// billingMethod is grok's ACP extension behind its own usage view.
const billingMethod = "_x.ai/billing"

const periodWeekly = "USAGE_PERIOD_TYPE_WEEKLY"

type cents struct {
	Val int64 `json:"val"`
}

// billingReport is the billing extension's answer: how much of the plan's
// allowance the current week or month has used, and any credit beyond it.
type billingReport struct {
	Config *struct {
		CreditUsagePercent *float64 `json:"creditUsagePercent"`
		CurrentPeriod      struct {
			Type string `json:"type"`
			End  string `json:"end"`
		} `json:"currentPeriod"`
		OnDemandCap    cents `json:"onDemandCap"`
		OnDemandUsed   cents `json:"onDemandUsed"`
		PrepaidBalance cents `json:"prepaidBalance"`
	} `json:"config"`
	SubscriptionTier string `json:"subscription_tier"`
}

func (r *Runner) probeUsage(ctx context.Context, credentialEnv map[string]string) (*bossanovav1.RateLimitStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, usageProbeTimeout)
	defer cancel()
	raw, err := r.probeACP(ctx, credentialEnv, billingMethod)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Result billingReport `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("decode grok billing: %w", err)
	}
	return rateLimitStatus(envelope.Result)
}

func rateLimitStatus(report billingReport) (*bossanovav1.RateLimitStatus, error) {
	cfg := report.Config
	if cfg == nil || cfg.CreditUsagePercent == nil {
		return nil, errors.New("grok reported no plan usage")
	}
	util := *cfg.CreditUsagePercent / 100
	st := &bossanovav1.RateLimitStatus{PlanTier: report.SubscriptionTier}
	if cfg.CurrentPeriod.Type == periodWeekly {
		st.Util_7D, st.Reset_7D = util, parseReset(cfg.CurrentPeriod.End)
	} else {
		st.ModelWindows = []*bossanovav1.UsageModelWindow{{ModelName: "Monthly", Util: util, ResetsAt: parseReset(cfg.CurrentPeriod.End)}}
	}
	hasExtraCredit := cfg.PrepaidBalance.Val > 0 || cfg.OnDemandCap.Val > cfg.OnDemandUsed.Val
	switch {
	case util >= 1 && !hasExtraCredit:
		st.Limited = true
		st.Status = bossanovav1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_RATE_LIMITED
	case util >= usageWarningUtil:
		st.Status = bossanovav1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_WARNING
	default:
		st.Status = bossanovav1.RateLimitPlanStatus_RATE_LIMIT_PLAN_STATUS_ACTIVE
	}
	return st, nil
}

func parseReset(s string) *timestamppb.Timestamp {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return timestamppb.New(t)
}
