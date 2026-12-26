package trackerread

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/recurser/bossalib/kit/ghlabel"
	"github.com/recurser/bossd/internal/setupcheck"
)

const defaultEndpoint = "https://api.linear.app/graphql"

const requestTimeout = 15 * time.Second

const responseLimit = 1 << 20

const (
	teamsQuery = `{ teams(first: 250) { nodes { id name key } pageInfo { hasNextPage } } }`

	statesQuery = `query TeamStates($teamId: String!) {
  team(id: $teamId) { states(first: 250) { nodes { id name type } pageInfo { hasNextPage } } }
}`

	labelsQuery = `query FindLabels($labels: IssueLabelFilter) {
  issueLabels(first: 250, filter: $labels) { nodes { id name isGroup team { id } } pageInfo { hasNextPage } }
}`
)

type APIError struct {
	op, class string
}

func (e *APIError) Class() string { return e.class }

func (e *APIError) Error() string { return e.op + ": " + e.class }

// Client reads tracker metadata without retaining credentials. One client serves
// every repo, so each Linear read names its endpoint; empty means Linear's own.
type Client struct {
	HTTPClient *http.Client
	GitHub     ghlabel.Client
}

func (c *Client) do(ctx context.Context, endpoint, key, op, query string, variables map[string]any, out any) error {
	fail := func(class string) error { return &APIError{op: op, class: class} }
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request := map[string]any{"query": query}
	if variables != nil {
		request["variables"] = variables
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return fail("request failed")
	}
	if endpoint == "" {
		endpoint = defaultEndpoint
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fail("request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", key)
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fail("request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Data   json.RawMessage `json:"data"`
		Errors []graphQLError  `json:"errors"`
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	readable := readErr == nil && len(data) <= responseLimit && json.Unmarshal(data, &body) == nil
	class := ""
	if readable {
		class = graphQLErrorClass(body.Errors)
	}

	switch {
	case readable && class == "unauthorized",
		resp.StatusCode == http.StatusUnauthorized:
		return fail("unauthorized")
	case readable && class == "forbidden", resp.StatusCode == http.StatusForbidden:
		return fail("forbidden")
	case resp.StatusCode != http.StatusOK:
		return fail(fmt.Sprintf("HTTP status %d", resp.StatusCode))
	case !readable:
		return fail("unreadable response")
	case len(body.Errors) > 0:
		return fail(graphQLErrorClass(body.Errors))
	case len(body.Data) == 0 || string(body.Data) == "null":
		return fail("unreadable response")
	}
	if err := json.Unmarshal(body.Data, out); err != nil {
		return fail("unreadable response")
	}
	return nil
}

type graphQLError struct {
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

func graphQLErrorClass(errs []graphQLError) string {
	if len(errs) == 0 {
		return ""
	}
	for _, e := range errs {
		switch strings.ToUpper(e.Extensions.Code) {
		case "AUTHENTICATION_ERROR", "UNAUTHENTICATED":
			return "unauthorized"
		case "FORBIDDEN":
			return "forbidden"
		}
	}
	return "GraphQL error"
}

type pageInfo struct {
	HasNextPage bool `json:"hasNextPage"`
}

func (c *Client) ListTeams(ctx context.Context, endpoint, key string) ([]setupcheck.TrackerTeam, error) {
	const op = "list Linear teams"
	var data struct {
		Teams *struct {
			Nodes []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"nodes"`
			PageInfo pageInfo `json:"pageInfo"`
		} `json:"teams"`
	}
	if err := c.do(ctx, endpoint, key, op, teamsQuery, nil, &data); err != nil {
		return nil, err
	}
	if data.Teams == nil {
		return nil, &APIError{op: op, class: "unreadable response"}
	}
	if data.Teams.PageInfo.HasNextPage {
		return nil, &APIError{op: op, class: "truncated"}
	}
	teams := make([]setupcheck.TrackerTeam, 0, len(data.Teams.Nodes))
	for _, n := range data.Teams.Nodes {
		if strings.TrimSpace(n.Name) == "" {
			return nil, &APIError{op: op, class: "unreadable response"}
		}
		teams = append(teams, setupcheck.TrackerTeam{ID: n.ID, Name: n.Name, Key: n.Key})
	}
	return teams, nil
}

func (c *Client) ListStates(ctx context.Context, endpoint, key, teamID string) ([]string, error) {
	const op = "list Linear workflow states"
	var data struct {
		Team *struct {
			States *struct {
				Nodes []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
					Type string `json:"type"`
				} `json:"nodes"`
				PageInfo pageInfo `json:"pageInfo"`
			} `json:"states"`
		} `json:"team"`
	}
	if err := c.do(ctx, endpoint, key, op, statesQuery, map[string]any{"teamId": teamID}, &data); err != nil {
		return nil, err
	}
	if data.Team == nil || data.Team.States == nil {
		return nil, &APIError{op: op, class: "unreadable response"}
	}
	if data.Team.States.PageInfo.HasNextPage {
		return nil, &APIError{op: op, class: "truncated"}
	}
	states := make([]string, 0, len(data.Team.States.Nodes))
	for _, n := range data.Team.States.Nodes {
		if strings.TrimSpace(n.Name) == "" {
			return nil, &APIError{op: op, class: "unreadable response"}
		}
		states = append(states, n.Name)
	}
	return states, nil
}

func labelFilter(names []string) map[string]any {
	or := make([]map[string]any, 0, len(names))
	for _, name := range names {
		or = append(or, map[string]any{"name": map[string]any{"eqIgnoreCase": name}})
	}
	return map[string]any{"or": or}
}

func (c *Client) FindLabels(ctx context.Context, endpoint, key, teamID string, names []string) ([]string, error) {
	const op = "find Linear labels"
	unique := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		if key := strings.ToLower(name); name != "" && !seen[key] {
			seen[key] = true
			unique = append(unique, name)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}
	var data struct {
		IssueLabels *struct {
			Nodes []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				IsGroup bool   `json:"isGroup"`
				Team    *struct {
					ID string `json:"id"`
				} `json:"team"`
			} `json:"nodes"`
			PageInfo pageInfo `json:"pageInfo"`
		} `json:"issueLabels"`
	}
	if err := c.do(ctx, endpoint, key, op, labelsQuery, map[string]any{"labels": labelFilter(unique)}, &data); err != nil {
		return nil, err
	}
	if data.IssueLabels == nil {
		return nil, &APIError{op: op, class: "unreadable response"}
	}
	if data.IssueLabels.PageInfo.HasNextPage {
		return nil, &APIError{op: op, class: "truncated"}
	}
	var labels []string
	for _, n := range data.IssueLabels.Nodes {
		// A group label cannot be applied to an issue, and another team's label
		// is invisible to this team's issues: neither can satisfy a role.
		if n.IsGroup || strings.TrimSpace(n.Name) == "" {
			continue
		}
		if n.Team != nil && n.Team.ID != teamID {
			continue
		}
		labels = append(labels, n.Name)
	}
	return labels, nil
}

func (c *Client) GitHubLabels(ctx context.Context, repository string) ([]string, error) {
	names, err := c.GitHub.List(ctx, repository)
	if err == nil {
		return names, nil
	}
	class := "gh failed"
	if strings.Contains(err.Error(), "truncated") {
		class = "truncated"
	} else if strings.Contains(err.Error(), "unreadable") {
		class = "unreadable labels"
	}
	return nil, &APIError{op: "gh label list", class: class}
}
