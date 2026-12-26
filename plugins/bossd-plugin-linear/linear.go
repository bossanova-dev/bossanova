package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// issueNumberRe matches the first contiguous run of digits in a query so we
// can recover an issue number from inputs like "1181" or "FRE-1181". Linear
// stores per-team integer numbers, not the prefixed identifier, so this is the
// piece we can actually push down to the API.
var issueNumberRe = regexp.MustCompile(`\d+`)

// identifierQueryRe matches an identifier-shaped query ("ENG2-42") and
// captures the number after the dash, so digits in a team key are not
// mistaken for the issue number.
var identifierQueryRe = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z0-9]*-(\d+)\s*$`)

// extractIssueNumber pulls the issue number out of query (the number after the
// dash for an identifier-shaped query, else the first integer), returning ok=false
// when no digits are present or the run overflows int (e.g. a 20-digit blob).
func extractIssueNumber(query string) (int, bool) {
	match := issueNumberRe.FindString(query)
	if m := identifierQueryRe.FindStringSubmatch(query); m != nil {
		match = m[1]
	}
	if match == "" {
		return 0, false
	}
	n, err := strconv.Atoi(match)
	if err != nil {
		return 0, false
	}
	return n, true
}

// httpClient is used for Linear API requests with a 30-second timeout to prevent
// hung connections from blocking the TUI indefinitely.
var httpClient = &http.Client{Timeout: 30 * time.Second}

// defaultLinearEndpoint is the production Linear GraphQL endpoint.
const defaultLinearEndpoint = "https://api.linear.app/graphql"

// defaultIssuePageSize caps the issue list Linear returns. Linear's
// connection default is 50 and its maximum is 250; 100 stays conservative
// because every node carries its full description and the result crosses a
// gRPC hop on the default 4 MiB receive limit.
//
// This is a hard, single-page truncation: FetchIssues requests no pageInfo
// and follows no cursor, so with orderBy createdAt descending anything past
// this cap is simply not returned. Including backlog-type states widened the
// candidate set, and raising the cap only *mitigates* the resulting
// displacement of older active work — it does not guarantee the list is
// complete. A workspace with more selectable issues than this reaches the
// rest through titleQuery (the substring/number filter below), not by
// scrolling the default list.
const defaultIssuePageSize = 100

// linearClient is a GraphQL client for the Linear API.
type linearClient struct {
	apiKey   string
	endpoint string
}

// newLinearClient creates a new Linear client with the given API key. endpoint
// is the request's Linear compatible API, which the daemon sends only for a
// trusted repo that declares one. Empty means resolveLinearEndpoint: the
// production endpoint, or LINEAR_API_ENDPOINT in an `e2e` build so integration
// tests can route traffic to a local httptest.Server. Keeping the override
// behind that tag ensures the shipped plugin binary has no env-var redirect
// surface.
func newLinearClient(apiKey, endpoint string) *linearClient {
	if endpoint == "" {
		endpoint = resolveLinearEndpoint()
	}
	return &linearClient{
		apiKey:   apiKey,
		endpoint: endpoint,
	}
}

// linearIssue represents an issue fetched from Linear.
type linearIssue struct {
	Identifier  string `json:"identifier"` // e.g., "ENG-123"
	Title       string `json:"title"`
	Description string `json:"description"`
	BranchName  string `json:"branchName"`
	URL         string `json:"url"`
	State       string `json:"state"`
	// ParentIdentifier is empty for an issue with no parent.
	ParentIdentifier string `json:"parentIdentifier"`
}

// graphqlRequest is the structure for a GraphQL query request.
type graphqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

// graphqlResponse is the structure for a GraphQL query response.
type graphqlResponse struct {
	Data   *graphqlData   `json:"data,omitempty"`
	Errors []graphqlError `json:"errors,omitempty"`
}

type graphqlError struct {
	Message string `json:"message"`
}

type graphqlData struct {
	Issues struct {
		Nodes []struct {
			Identifier  string `json:"identifier"`
			Title       string `json:"title"`
			Description string `json:"description"`
			BranchName  string `json:"branchName"`
			URL         string `json:"url"`
			State       struct {
				Name string `json:"name"`
			} `json:"state"`
			Parent *struct {
				Identifier string `json:"identifier"`
			} `json:"parent"`
		} `json:"nodes"`
	} `json:"issues"`
}

// FetchIssues retrieves issues from Linear filtered by workflow state type.
// Uses the stable state type field ("backlog", "unstarted", "started")
// rather than customizable display names which vary across workspaces.
//
// Results are always capped at defaultIssuePageSize and ordered by createdAt
// descending; there is no pagination, so a larger result set is truncated.
//
// When titleQuery is non-empty, a case-insensitive substring filter on title
// is pushed to the API so the search reaches issues beyond that first page.
// If titleQuery also contains digits, the integer is OR'd in as a number
// filter so searching by issue number (e.g. "1181" or "FRE-1181") finds the
// matching issue even when the title doesn't contain those digits. An empty
// titleQuery returns the most recently created selectable issues.
func (c *linearClient) FetchIssues(ctx context.Context, titleQuery string) ([]linearIssue, error) {
	// GraphQL query to fetch issues across all accessible teams, filtered by
	// state type and (optionally) by title and/or issue number. The filter
	// shape is built dynamically below so we can omit clauses Linear would
	// otherwise reject (a number filter has no null form). state.type uses
	// the stable values triage / backlog / unstarted / started / completed /
	// canceled.
	query := `
		query Issues($filter: IssueFilter!, $first: Int!) {
			issues(filter: $filter, first: $first, orderBy: createdAt) {
				nodes {
					identifier
					title
					description
					branchName
					url
					state {
						name
					}
					parent {
						identifier
					}
				}
			}
		}
	`

	// Backlog issues are selectable too — users repeatedly could not find
	// their issue in the picker because it sat in the backlog. `triage`
	// (Linear's un-committed inbox), `completed`, and `canceled` remain
	// deliberately excluded: you don't start a session on finished work.
	filter := map[string]any{
		"state": map[string]any{
			"type": map[string]any{
				"in": []string{"backlog", "unstarted", "started"},
			},
		},
	}
	if titleQuery != "" {
		titleClause := map[string]any{
			"title": map[string]any{"containsIgnoreCase": titleQuery},
		}
		// When the query contains digits (a bare number like "1181" or an
		// identifier like "FRE-1181"), OR a number filter alongside the title
		// match. Without this, typing an issue number wipes the cached row
		// because Linear titles rarely contain the number itself.
		if num, ok := extractIssueNumber(titleQuery); ok {
			filter["or"] = []map[string]any{
				titleClause,
				{"number": map[string]any{"eq": num}},
			}
		} else {
			// Lift the single title clause to the top level — wrapping it in
			// a one-element `or` is valid but pointlessly noisy.
			filter["title"] = titleClause["title"]
		}
	}

	reqBody := graphqlRequest{
		Query:     query,
		Variables: map[string]any{"filter": filter, "first": defaultIssuePageSize},
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	// Linear uses the API key directly in the Authorization header (no "Bearer" prefix for personal API keys)
	req.Header.Set("Authorization", c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("linear API error (status %d): %s: read response body: %w", resp.StatusCode, string(body), err)
		}
		return nil, fmt.Errorf("linear API error (status %d): %s", resp.StatusCode, string(body))
	}

	var graphqlResp graphqlResponse
	if err := json.NewDecoder(resp.Body).Decode(&graphqlResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	if len(graphqlResp.Errors) > 0 {
		return nil, fmt.Errorf("GraphQL errors: %s", graphqlResp.Errors[0].Message)
	}

	if graphqlResp.Data == nil {
		return nil, fmt.Errorf("no data in response")
	}

	// Map the GraphQL response to linearIssue structs
	nodes := graphqlResp.Data.Issues.Nodes
	issues := make([]linearIssue, 0, len(nodes))
	for _, node := range nodes {
		var parent string
		if node.Parent != nil {
			parent = node.Parent.Identifier
		}
		issues = append(issues, linearIssue{
			ParentIdentifier: parent,
			Identifier:       node.Identifier,
			Title:            node.Title,
			Description:      node.Description,
			BranchName:       node.BranchName,
			URL:              node.URL,
			State:            node.State.Name,
		})
	}

	return issues, nil
}
