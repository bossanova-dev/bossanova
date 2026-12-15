// Package upstreamping checks a third-party upstream profile's key against its
// endpoint with one minimal Messages call before bossd stores or trusts it.
package upstreamping

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

// pingTimeout bounds the whole call; a stalled vendor must not hang an add.
const pingTimeout = 20 * time.Second

var noRedirectClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

// Pinger sends the check. Its zero value uses a client that never follows a
// redirect, so the key is sent only to the profile's own endpoint.
type Pinger struct {
	Client *http.Client
}

// Ping sends one max_tokens:1 Messages request for the profile's default model.
// It returns nil on a 2xx, domain.ErrUpstreamKeyRejected (wrapped) on 401 or 403, and a plain
// error for anything else. Neither the key nor the response body is ever part
// of the returned error.
func (p Pinger) Ping(ctx context.Context, profile *agentcred.UpstreamProfile) error {
	client := p.Client
	if client == nil {
		client = noRedirectClient
	}
	body, err := json.Marshal(map[string]any{
		"model":      profile.Models.Default,
		"max_tokens": 1,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
	})
	if err != nil {
		return fmt.Errorf("encode upstream ping: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	u := *profile.BaseURL
	u.Path = strings.TrimSuffix(u.Path, "/") + "/v1/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build upstream ping: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", "2023-06-01")
	switch profile.Scheme {
	case agentcred.AuthSchemeXAPIKey:
		req.Header.Set("x-api-key", profile.APIKey.Reveal())
	default:
		req.Header.Set("Authorization", "Bearer "+profile.APIKey.Reveal())
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upstream ping: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w (%s returned %d)", domain.ErrUpstreamKeyRejected, profile.BaseURL.Host, resp.StatusCode)
	default:
		return fmt.Errorf("upstream ping to %s returned %d", profile.BaseURL.Host, resp.StatusCode)
	}
}
