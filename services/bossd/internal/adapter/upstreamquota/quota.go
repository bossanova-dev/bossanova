// Package upstreamquota reads how much of a third-party subscription a vendor
// key has used, for the vendors that report it.
package upstreamquota

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

const (
	quotaTimeout = 10 * time.Second
	quotaPath    = "/api/monitor/usage/quota/limit"
)

// quotaHosts serve the GLM Coding Plan quota: Z.ai, and the same service in
// mainland China. Z.ai's own Claude Code plugin reads this path, but the API
// reference leaves it out, so its shape can change without notice.
var quotaHosts = map[string]bool{"api.z.ai": true, "open.bigmodel.cn": true}

// ThrottledError is the vendor refusing the read because it was asked too often.
// It says nothing about the subscription.
type ThrottledError struct{ Host string }

func (e *ThrottledError) Error() string { return e.Host + " throttled the quota read" }

// Reader reads quotas. Its zero value never follows a redirect, so the key goes
// only to the profile's own host.
type Reader struct {
	Transport http.RoundTripper
}

// Read returns the 5-hour and weekly use of the profile's subscription, without
// a status or fetch time. ok is false when the vendor reports none: it has no
// such endpoint, or the key has no plan. Neither the key nor the response body
// is ever part of the returned error.
func (r Reader) Read(ctx context.Context, profile *agentcred.UpstreamProfile) (snap domain.UsageSnapshot, ok bool, err error) {
	host := profile.BaseURL.Host
	if !quotaHosts[host] {
		return domain.UsageSnapshot{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, quotaTimeout)
	defer cancel()
	u := url.URL{Scheme: "https", Host: host, Path: quotaPath}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return domain.UsageSnapshot{}, false, fmt.Errorf("build quota read: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+profile.APIKey.Reveal())
	client := &http.Client{Transport: r.Transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return domain.UsageSnapshot{}, false, fmt.Errorf("quota read: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return domain.UsageSnapshot{}, false, &ThrottledError{Host: host}
	default:
		return domain.UsageSnapshot{}, false, fmt.Errorf("quota read from %s returned %d", host, resp.StatusCode)
	}
	var body quotaResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return domain.UsageSnapshot{}, false, fmt.Errorf("quota read from %s is not valid JSON", host)
	}
	snap, ok = body.snapshot()
	return snap, ok, nil
}

type quotaResponse struct {
	Data struct {
		Level  string       `json:"level"`
		Limits []quotaLimit `json:"limits"`
	} `json:"data"`
}

// quotaLimit is one window. Percentage is the used share rounded down, so 100
// means the window is spent.
type quotaLimit struct {
	Type          string   `json:"type"`
	Unit          int      `json:"unit"`
	Number        int      `json:"number"`
	Percentage    *float64 `json:"percentage"`
	NextResetTime int64    `json:"nextResetTime"`
}

// Units of a window's length. A week is one unitWeek on a credit plan and seven
// of something else on older ones, so only the unit identifies it.
const (
	unitHour = 3
	unitWeek = 6
)

// snapshot maps the windows it recognises. A refused key (which the vendor
// answers with HTTP 200 and no data), a key with no plan, and a changed response
// shape all have no window, so they read as "not reported", never as unused.
func (q quotaResponse) snapshot() (domain.UsageSnapshot, bool) {
	snap := domain.UsageSnapshot{PlanTier: q.Data.Level}
	ok := false
	for _, l := range q.Data.Limits {
		// TIME_LIMIT counts web tool calls, not model use.
		if l.Percentage == nil || (l.Type != "CREDIT_LIMIT" && l.Type != "TOKENS_LIMIT") {
			continue
		}
		used := *l.Percentage / 100
		var reset *time.Time
		if l.NextResetTime > 0 {
			t := time.UnixMilli(l.NextResetTime).UTC()
			reset = &t
		}
		switch {
		case l.Unit == unitHour && l.Number == 5:
			snap.Util5h, snap.Reset5h, ok = used, reset, true
		case l.Unit == unitWeek:
			snap.Util7d, snap.Reset7d, ok = used, reset, true
		}
	}
	return snap, ok
}
