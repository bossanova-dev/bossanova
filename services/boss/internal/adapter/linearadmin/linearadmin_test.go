package linearadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const (
	testAPIKey     = "lin_api_TEST-KEY-MARKER"
	testBodyMarker = "TEST-RESPONSE-BODY-MARKER"
	testTeamID     = "team-1"
)

func assertNoSecretLeak(t *testing.T, s string) {
	t.Helper()
	if strings.Contains(s, testBodyMarker) {
		t.Errorf("string echoes response body: %s", s)
	}
	if strings.Contains(s, testAPIKey) {
		t.Errorf("string echoes API key: %s", s)
	}
}

func TestNew(t *testing.T) {
	if c := New("  \t\n "); c != nil {
		t.Fatalf("New(blank) = %#v; want nil", c)
	}
	c := New("  " + testAPIKey + "  ")
	if c == nil {
		t.Fatal("New(valid) = nil; want non-nil Client")
	}
	if c.endpoint != defaultEndpoint || c.apiKey != testAPIKey || c.client == nil || c.client.Timeout != requestTimeout {
		t.Fatalf("New(valid) = %+v; want defaultEndpoint, trimmed key, 15s timeout", c)
	}
}

func TestAPIErrorAndErrorClass(t *testing.T) {
	err := NewAPIError("list Linear teams", "truncated")
	if err.Class() != "truncated" {
		t.Fatalf("Class() = %q; want truncated", err.Class())
	}
	if err.Error() != "list Linear teams: truncated" {
		t.Fatalf("Error() = %q; want 'list Linear teams: truncated'", err.Error())
	}
	if err.Unwrap() != nil {
		t.Fatalf("Unwrap() = %v; want nil", err.Unwrap())
	}
	wrapped := fmt.Errorf("wrap: %w", err)
	if got := ErrorClass(wrapped, "fallback"); got != "truncated" {
		t.Fatalf("ErrorClass(wrapped) = %q; want truncated", got)
	}
	if got := ErrorClass(errors.New("plain"), "fallback"); got != "fallback" {
		t.Fatalf("ErrorClass(plain) = %q; want fallback", got)
	}
	if got := ErrorClass(nil, "fallback"); got != "fallback" {
		t.Fatalf("ErrorClass(nil) = %q; want fallback", got)
	}
}

func TestClientRequestShapes(t *testing.T) {
	var auths []string
	var queries []string
	var labelFilterRaw json.RawMessage
	var createInputRaw json.RawMessage

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query     string                     `json:"query"`
			Variables map[string]json.RawMessage `json:"variables"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &req)
		auths = append(auths, r.Header.Get("Authorization"))
		queries = append(queries, req.Query)

		switch {
		case strings.Contains(req.Query, "teams("):
			_, _ = io.WriteString(w, `{"data":{"teams":{"nodes":[{"id":"team-1","name":"Example","key":"EX"}],"pageInfo":{"hasNextPage":false}}}}`)
		case strings.Contains(req.Query, "viewer"):
			_, _ = io.WriteString(w, `{"data":{"viewer":{"id":"u1","name":"Ada","email":"ada@acme.test","app":true,"organization":{"name":"Acme"}}}}`)
		case strings.Contains(req.Query, "states("):
			_, _ = io.WriteString(w, `{"data":{"team":{"states":{"nodes":[{"id":"s1","name":"Todo","type":"unstarted"}],"pageInfo":{"hasNextPage":false}}}}}`)
		case strings.Contains(req.Query, "issueLabels("):
			labelFilterRaw = req.Variables["labels"]
			_, _ = io.WriteString(w, `{"data":{"issueLabels":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}`)
		case strings.Contains(req.Query, "issueLabelCreate"):
			createInputRaw = req.Variables["input"]
			_, _ = io.WriteString(w, `{"data":{"issueLabelCreate":{"success":true,"issueLabel":{"id":"l1","name":"agent-plan","team":{"id":"team-1"}}}}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client := NewWithEndpoint(srv.URL, testAPIKey, srv.Client())
	ctx := context.Background()

	teams, hasNext, err := client.ListTeams(ctx)
	if err != nil || hasNext || !slices.Equal(teams, []Team{{ID: "team-1", Name: "Example", Key: "EX"}}) {
		t.Fatalf("ListTeams = %v, %v, %v", teams, hasNext, err)
	}
	viewer, err := client.Viewer(ctx)
	if err != nil || viewer != (Viewer{ID: "u1", Name: "Ada", Email: "ada@acme.test", App: true, Organization: "Acme"}) {
		t.Fatalf("Viewer = %+v, %v", viewer, err)
	}
	states, err := client.ListStates(ctx, testTeamID)
	if err != nil || !slices.Equal(states, []State{{ID: "s1", Name: "Todo", Type: "unstarted"}}) {
		t.Fatalf("ListStates = %v, %v", states, err)
	}
	if _, err := client.FindLabels(ctx, testTeamID, []string{"agent-build", "Needs-Human", "needs-human"}); err != nil {
		t.Fatalf("FindLabels: %v", err)
	}
	created, err := client.CreateLabel(ctx, testTeamID, "agent-plan")
	if err != nil || created != (Label{ID: "l1", Name: "agent-plan", TeamID: testTeamID}) {
		t.Fatalf("CreateLabel = %+v, %v", created, err)
	}

	for _, got := range auths {
		if got != testAPIKey {
			t.Fatalf("Authorization = %q; want raw API key without Bearer prefix", got)
		}
	}
	joined := strings.Join(queries, "\n")
	for _, want := range []string{"teams(first: 250)", "states(first: 250)", "issueLabels(first: 250, filter: $labels)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no query contains %q:\n%s", want, joined)
		}
	}
	const wantFilter = `{"or":[{"name":{"eqIgnoreCase":"agent-build"}},{"name":{"eqIgnoreCase":"Needs-Human"}}]}`
	if string(labelFilterRaw) != wantFilter {
		t.Errorf("label filter = %s; want %s", labelFilterRaw, wantFilter)
	}
	if string(createInputRaw) != `{"name":"agent-plan","teamId":"team-1"}` {
		t.Errorf("create input = %s; want team-scoped agent-plan", createInputRaw)
	}
}

func TestFindLabelsScopesToTeamAndWorkspace(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{"data":{"issueLabels":{"nodes":[
			{"id":"g","name":"epic","isGroup":true,"team":{"id":"team-1"}},
			{"id":"other","name":"agent-build","isGroup":false,"team":{"id":"team-2"}},
			{"id":"ws","name":"agent-plan","isGroup":false,"team":null},
			{"id":"child","name":"needs-human","isGroup":false,"team":{"id":"team-1"}},
			{"id":"blank","name":"   ","isGroup":false,"team":{"id":"team-1"}}
		],"pageInfo":{"hasNextPage":false}}}}`)
	}))
	defer srv.Close()

	client := NewWithEndpoint(srv.URL, testAPIKey, srv.Client())
	if empty, err := client.FindLabels(context.Background(), testTeamID, nil); err != nil || len(empty) != 0 || calls != 0 {
		t.Fatalf("FindLabels(nil) = %v, %v (calls=%d); want nil, nil, 0", empty, err, calls)
	}

	labels, err := client.FindLabels(context.Background(), testTeamID, []string{"epic", "agent-build", "agent-plan", "needs-human"})
	if err != nil {
		t.Fatalf("FindLabels: %v", err)
	}
	var got []string
	for _, l := range labels {
		got = append(got, l.ID)
	}
	if strings.Join(got, ",") != "ws,child" {
		t.Fatalf("labels = %v; want workspace and target-team labels only", got)
	}
	if labels[0].TeamID != "" || labels[1].TeamID != testTeamID {
		t.Fatalf("labels TeamIDs = %+v; want empty for ws, %q for child", labels, testTeamID)
	}
}

func TestClientErrorsAreClassOnly(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		class  string
		call   func(*Client) error
	}{
		{
			name:   "teams 401",
			status: http.StatusUnauthorized,
			body:   `{"errors":[{"message":"` + testBodyMarker + ` ` + testAPIKey + `"}]}`,
			class:  "unauthorized",
			call:   func(c *Client) error { _, _, err := c.ListTeams(context.Background()); return err },
		},
		{
			name:   "viewer 500",
			status: http.StatusInternalServerError,
			body:   testBodyMarker + " " + testAPIKey,
			class:  "HTTP status 500",
			call:   func(c *Client) error { _, err := c.Viewer(context.Background()); return err },
		},
		{
			name:   "states GraphQL error",
			status: http.StatusOK,
			body:   `{"errors":[{"message":"` + testBodyMarker + `"}]}`,
			class:  "GraphQL error",
			call:   func(c *Client) error { _, err := c.ListStates(context.Background(), testTeamID); return err },
		},
		{
			name:   "labels 403",
			status: http.StatusForbidden,
			body:   testBodyMarker,
			class:  "HTTP status 403",
			call: func(c *Client) error {
				_, err := c.FindLabels(context.Background(), testTeamID, []string{"epic"})
				return err
			},
		},
		{
			name:   "AUTHENTICATION_ERROR on HTTP 400",
			status: http.StatusBadRequest,
			body:   `{"errors":[{"message":"` + testBodyMarker + `","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`,
			class:  "unauthorized",
			call:   func(c *Client) error { _, err := c.Viewer(context.Background()); return err },
		},
		{
			name:   "FORBIDDEN GraphQL code on create",
			status: http.StatusOK,
			body:   `{"errors":[{"message":"` + testBodyMarker + `","extensions":{"code":"FORBIDDEN"}}]}`,
			class:  "forbidden",
			call:   func(c *Client) error { _, err := c.CreateLabel(context.Background(), testTeamID, "epic"); return err },
		},
		{
			name:   "create success false",
			status: http.StatusOK,
			body:   `{"data":{"issueLabelCreate":{"success":false,"issueLabel":null}}}`,
			class:  "not created",
			call:   func(c *Client) error { _, err := c.CreateLabel(context.Background(), testTeamID, "epic"); return err },
		},
		{
			name:   "unreadable JSON",
			status: http.StatusOK,
			body:   "not json " + testBodyMarker,
			class:  "unreadable response",
			call:   func(c *Client) error { _, err := c.Viewer(context.Background()); return err },
		},
		{
			name:   "null data",
			status: http.StatusOK,
			body:   `{"data":null}`,
			class:  "unreadable response",
			call:   func(c *Client) error { _, err := c.Viewer(context.Background()); return err },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()

			err := tc.call(NewWithEndpoint(srv.URL, testAPIKey, srv.Client()))
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Class() != tc.class {
				t.Fatalf("err = %v; want *APIError class %q", err, tc.class)
			}
			assertNoSecretLeak(t, err.Error())
		})
	}
}

func TestClientTruncatedPagesFailClosed(t *testing.T) {
	t.Run("ListStates fails closed on hasNextPage", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"team":{"states":{"nodes":[{"id":"s1","name":"Todo","type":"unstarted"}],"pageInfo":{"hasNextPage":true}}}}}`)
		}))
		defer srv.Close()

		_, err := NewWithEndpoint(srv.URL, testAPIKey, srv.Client()).ListStates(context.Background(), testTeamID)
		if got := ErrorClass(err, ""); got != "truncated" {
			t.Fatalf("ListStates err = %v (class %q); want truncated", err, got)
		}
	})

	t.Run("FindLabels fails closed on hasNextPage", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"issueLabels":{"nodes":[{"id":"l1","name":"epic","isGroup":false,"team":{"id":"team-1"}}],"pageInfo":{"hasNextPage":true}}}}`)
		}))
		defer srv.Close()

		_, err := NewWithEndpoint(srv.URL, testAPIKey, srv.Client()).FindLabels(context.Background(), testTeamID, []string{"epic"})
		if got := ErrorClass(err, ""); got != "truncated" {
			t.Fatalf("FindLabels err = %v (class %q); want truncated", err, got)
		}
	})

	t.Run("ListTeams surfaces hasNextPage", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"data":{"teams":{"nodes":[{"id":"t1","name":"Alpha","key":"ALP"}],"pageInfo":{"hasNextPage":true}}}}`)
		}))
		defer srv.Close()

		teams, hasNext, err := NewWithEndpoint(srv.URL, testAPIKey, srv.Client()).ListTeams(context.Background())
		if err != nil || !hasNext || len(teams) != 1 {
			t.Fatalf("ListTeams = %v, %v, %v; want 1 team with hasNextPage=true", teams, hasNext, err)
		}
	})
}
