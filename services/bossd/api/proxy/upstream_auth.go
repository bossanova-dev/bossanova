package proxy

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/recurser/bossalib/agentcred"
	"github.com/recurser/bossd/internal/domain"
)

// upstreamBase is the endpoint a request goes to under auth: the profile's base
// URL for a third-party account, else the proxy's Anthropic upstream.
func upstreamBase(anthropic *url.URL, auth domain.UpstreamAuth) *url.URL {
	if profile := auth.Profile(); profile != nil {
		return profile.BaseURL
	}
	return anthropic
}

// setUpstreamAuth writes auth into an outbound request's headers.
func setUpstreamAuth(h http.Header, auth domain.UpstreamAuth) {
	switch profile := auth.Profile(); {
	case profile != nil:
		// The sentinel and any client auth are Anthropic's; only the profile's
		// key in its own scheme may reach the third-party endpoint.
		h.Del("Authorization")
		h.Del("x-api-key")
		switch profile.Scheme {
		case agentcred.AuthSchemeXAPIKey:
			h.Set("x-api-key", profile.APIKey.Reveal())
		default:
			h.Set("Authorization", "Bearer "+profile.APIKey.Reveal())
		}
	case auth.OAuthToken() != "":
		h.Set("Authorization", "Bearer "+auth.OAuthToken())
		// When we supply the account's OAuth bearer, the client's sentinel
		// x-api-key (BOS-326) must never reach upstream — otherwise upstream sees
		// an api-key request and bills console/pay-per-use instead of the
		// subscription. Dropping it leaves only the OAuth bearer.
		h.Del("x-api-key")
	case h.Get("x-api-key") == domain.SentinelAPIKey:
		// If CurrentUpstream is temporarily unavailable, fail closed for the
		// managed sentinel: never forward it as an upstream API key.
		h.Del("x-api-key")
	}
}

// upstreamBody returns the request bytes to send under auth. A profile's
// endpoint serves only its own model ids, so the top-level model is mapped
// through the profile's model map; Anthropic bodies pass through unchanged.
func upstreamBody(buffered []byte, auth domain.UpstreamAuth) []byte {
	profile := auth.Profile()
	if profile == nil {
		return buffered
	}
	return rewriteModel(buffered, profile.Models)
}

// rewriteModel maps a JSON body's top-level "model" through models. A body that
// is not a JSON object, or has no string model, is returned as is.
func rewriteModel(body []byte, models agentcred.ModelMap) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return body
	}
	var requested string
	if raw, ok := fields["model"]; !ok || json.Unmarshal(raw, &requested) != nil {
		return body
	}
	mapped := models.For(requested)
	if mapped == requested {
		return body
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(mapped) != nil {
		return body
	}
	fields["model"] = bytes.TrimSpace(out.Bytes())
	out.Reset()
	if enc.Encode(fields) != nil {
		return body
	}
	return bytes.TrimSpace(out.Bytes())
}

// topLevelModel returns the request body's top-level "model" string, or "" when
// the body is not a JSON object or carries no string model.
func topLevelModel(body []byte) string {
	var fields struct {
		Model json.RawMessage `json:"model"`
	}
	if json.Unmarshal(body, &fields) != nil {
		return ""
	}
	var model string
	if json.Unmarshal(fields.Model, &model) != nil {
		return ""
	}
	return model
}
