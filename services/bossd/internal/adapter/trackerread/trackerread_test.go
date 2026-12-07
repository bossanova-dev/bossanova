package trackerread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/recurser/bossalib/kit/ghlabel"
)

func TestLinearReads_BossInit_AC276504_AC276505(t *testing.T) {
	const key = "recognizable-secret-key"
	for _, source := range []string{"teams", "states", "labels"} {
		for _, tc := range []struct {
			name, body, class string
			status            int
		}{
			{"valid", "", "", 200}, {"truncated", "", "truncated", 200},
			{"unauthorized", `{"errors":[{"extensions":{"code":"AUTHENTICATION_ERROR"}}]}`, "unauthorized", 400},
			{"401", key, "unauthorized", 401}, {"403", key, "forbidden", 403},
			{"forbidden", `{"errors":[{"extensions":{"code":"FORBIDDEN"}}]}`, "forbidden", 200},
			{"500", key, "HTTP status 500", 500}, {"invalid", key, "unreadable response", 200},
			{"null", `{"data":null}`, "unreadable response", 200},
			{"graphql", `{"errors":[{"message":"recognizable-secret-key"}]}`, "GraphQL error", 200},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != key {
						t.Error("raw authorization missing")
					}
					var request struct {
						Query string `json:"query"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
					}
					if strings.Contains(request.Query, "mutation") || !strings.Contains(request.Query, "first: 250") {
						t.Errorf("non-read query %s", request.Query)
					}
					w.WriteHeader(tc.status)
					if tc.body != "" {
						_, _ = fmt.Fprint(w, tc.body)
						return
					}
					page := fmt.Sprintf(`"pageInfo":{"hasNextPage":%t}`, tc.name == "truncated")
					switch source {
					case "teams":
						_, _ = fmt.Fprintf(w, `{"data":{"teams":{"nodes":[{"id":"team","name":"Team","key":"TEAM"}],%s}}}`, page)
					case "states":
						_, _ = fmt.Fprintf(w, `{"data":{"team":{"states":{"nodes":[{"name":"Todo"}],%s}}}}`, page)
					case "labels":
						_, _ = fmt.Fprintf(w, `{"data":{"issueLabels":{"nodes":[{"name":"team-label","team":{"id":"team"}},{"name":"workspace"},{"name":"group","isGroup":true},{"name":"other","team":{"id":"other"}}],%s}}}`, page)
					}
				}))
				defer srv.Close()
				c := &Client{Endpoint: srv.URL, HTTPClient: srv.Client()}
				var err error
				switch source {
				case "teams":
					var gotLen int
					teams, e := c.ListTeams(t.Context(), key)
					err = e
					gotLen = len(teams)
					if err == nil && gotLen != 1 {
						t.Errorf("teams=%v", teams)
					}
				case "states":
					states, e := c.ListStates(t.Context(), key, "team")
					err = e
					if err == nil && !reflect.DeepEqual(states, []string{"Todo"}) {
						t.Errorf("states=%v", states)
					}
				case "labels":
					labels, e := c.FindLabels(t.Context(), key, "team", []string{"team-label", "workspace"})
					err = e
					if err == nil && !reflect.DeepEqual(labels, []string{"team-label", "workspace"}) {
						t.Errorf("labels=%v", labels)
					}
				}
				if tc.class == "" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				var classified interface{ Class() string }
				if !errors.As(err, &classified) || classified.Class() != tc.class {
					t.Fatalf("error=%v want %s", err, tc.class)
				}
				if strings.Contains(err.Error(), key) {
					t.Fatal("key leaked")
				}
			})
		}
	}
}

func TestGitHubReads_BossInit_AC276504_AC276505(t *testing.T) {
	for _, tc := range []struct {
		name, body, class string
		fail              bool
	}{
		{"valid", `[{"name":"One"}]`, "", false}, {"invalid", "secret-stderr", "unreadable labels", false},
		{"failed", "secret-stderr", "gh failed", true}, {"truncated", strings.Repeat(`{"name":"label"},`, 999) + `{"name":"label"}`, "truncated", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{GitHub: ghlabel.Client{Run: func(_ context.Context, args ...string) ([]byte, error) {
				if !reflect.DeepEqual(args, []string{"label", "list", "--repo", "acme/app", "--limit", "1000", "--json", "name"}) {
					t.Fatalf("args=%v", args)
				}
				if tc.fail {
					return nil, errors.New(tc.body)
				}
				body := tc.body
				if tc.name == "truncated" {
					body = "[" + body + "]"
				}
				return []byte(body), nil
			}}}
			got, err := c.GitHubLabels(t.Context(), "acme/app")
			if tc.class == "" {
				if err != nil || !reflect.DeepEqual(got, []string{"One"}) {
					t.Fatalf("got=%v err=%v", got, err)
				}
				return
			}
			var classified interface{ Class() string }
			if !errors.As(err, &classified) || classified.Class() != tc.class || strings.Contains(err.Error(), "secret") {
				t.Fatalf("err=%v want %s", err, tc.class)
			}
		})
	}
}
