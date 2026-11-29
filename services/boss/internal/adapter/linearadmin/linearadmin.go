package linearadmin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultEndpoint = "https://api.linear.app/graphql"

const requestTimeout = 15 * time.Second

const responseLimit = 1 << 20

const (
	teamsQuery = `{ teams(first: 250) { nodes { id name key } pageInfo { hasNextPage } } }`

	viewerQuery = `{ viewer { id name email app organization { name } } }`

	statesQuery = `query TeamStates($teamId: String!) {
  team(id: $teamId) { states(first: 250) { nodes { id name type } pageInfo { hasNextPage } } }
}`

	labelsQuery = `query FindLabels($labels: IssueLabelFilter) {
  issueLabels(first: 250, filter: $labels) { nodes { id name isGroup team { id } } pageInfo { hasNextPage } }
}`

	createLabelMutation = `mutation CreateLabel($input: IssueLabelCreateInput!) {
  issueLabelCreate(input: $input) { success issueLabel { id name team { id } } }
}`
)

type Team struct {
	ID, Name, Key string
}

type Viewer struct {
	ID, Name, Email, Organization string
	App                           bool
}

type State struct {
	ID, Name, Type string
}

type Label struct {
	ID, Name, TeamID string
}

type Admin interface {
	ListTeams(ctx context.Context) (teams []Team, hasNextPage bool, err error)
	Viewer(ctx context.Context) (Viewer, error)
	ListStates(ctx context.Context, teamID string) ([]State, error)
	FindLabels(ctx context.Context, teamID string, names []string) ([]Label, error)
	CreateLabel(ctx context.Context, teamID, name string) (Label, error)
}

type APIError struct {
	op, class string
	err       error
}

func NewAPIError(op, class string) *APIError {
	return &APIError{op: op, class: class}
}

func (e *APIError) Class() string { return e.class }

func (e *APIError) Error() string { return e.op + ": " + e.class }

func (e *APIError) Unwrap() error { return e.err }

func ErrorClass(err error, fallback string) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.class
	}
	return fallback
}

// Client is the production GraphQL Admin client. It sends the raw API key in
// Authorization with no Bearer prefix, as Linear personal API keys require.
type Client struct {
	endpoint string
	apiKey   string
	client   *http.Client
}

func New(key string) *Client {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	return &Client{
		endpoint: defaultEndpoint,
		apiKey:   key,
		client:   &http.Client{Timeout: requestTimeout},
	}
}

func NewWithEndpoint(endpoint, key string, client *http.Client) *Client {
	return &Client{
		endpoint: endpoint,
		apiKey:   strings.TrimSpace(key),
		client:   client,
	}
}

func (c *Client) do(ctx context.Context, op, query string, variables map[string]any, out any) error {
	fail := func(class string, err error) error { return &APIError{op: op, class: class, err: err} }
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request := map[string]any{"query": query}
	if variables != nil {
		request["variables"] = variables
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return fail("request could not be encoded", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fail("request could not be built", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.apiKey)
	httpClient := c.client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fail("request failed", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Data   json.RawMessage `json:"data"`
		Errors []graphQLError  `json:"errors"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, responseLimit)).Decode(&body)
	// Linear reports a rejected key as a GraphQL AUTHENTICATION_ERROR, often on
	// a non-200 status, so the code is consulted before the status.
	switch {
	case decodeErr == nil && graphQLErrorClass(body.Errors) == "unauthorized",
		resp.StatusCode == http.StatusUnauthorized:
		return fail("unauthorized", nil)
	case resp.StatusCode != http.StatusOK:
		return fail(fmt.Sprintf("HTTP status %d", resp.StatusCode), nil)
	case decodeErr != nil:
		return fail("unreadable response", decodeErr)
	case len(body.Errors) > 0:
		return fail(graphQLErrorClass(body.Errors), nil)
	case len(body.Data) == 0 || string(body.Data) == "null":
		return fail("unreadable response", nil)
	}
	if err := json.Unmarshal(body.Data, out); err != nil {
		return fail("unreadable response", err)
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

func (c *Client) ListTeams(ctx context.Context) ([]Team, bool, error) {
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
	if err := c.do(ctx, op, teamsQuery, nil, &data); err != nil {
		return nil, false, err
	}
	if data.Teams == nil {
		return nil, false, &APIError{op: op, class: "unreadable response"}
	}
	teams := make([]Team, 0, len(data.Teams.Nodes))
	for _, n := range data.Teams.Nodes {
		if strings.TrimSpace(n.Name) == "" {
			return nil, false, &APIError{op: op, class: "unreadable response"}
		}
		teams = append(teams, Team{ID: n.ID, Name: n.Name, Key: n.Key})
	}
	return teams, data.Teams.PageInfo.HasNextPage, nil
}

func (c *Client) Viewer(ctx context.Context) (Viewer, error) {
	const op = "read Linear viewer"
	var data struct {
		Viewer *struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Email        string `json:"email"`
			App          bool   `json:"app"`
			Organization *struct {
				Name string `json:"name"`
			} `json:"organization"`
		} `json:"viewer"`
	}
	if err := c.do(ctx, op, viewerQuery, nil, &data); err != nil {
		return Viewer{}, err
	}
	if data.Viewer == nil || data.Viewer.Organization == nil {
		return Viewer{}, &APIError{op: op, class: "unreadable response"}
	}
	v := data.Viewer
	return Viewer{ID: v.ID, Name: v.Name, Email: v.Email, App: v.App, Organization: v.Organization.Name}, nil
}

func (c *Client) ListStates(ctx context.Context, teamID string) ([]State, error) {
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
	if err := c.do(ctx, op, statesQuery, map[string]any{"teamId": teamID}, &data); err != nil {
		return nil, err
	}
	if data.Team == nil || data.Team.States == nil {
		return nil, &APIError{op: op, class: "unreadable response"}
	}
	if data.Team.States.PageInfo.HasNextPage {
		return nil, &APIError{op: op, class: "truncated"}
	}
	states := make([]State, 0, len(data.Team.States.Nodes))
	for _, n := range data.Team.States.Nodes {
		if strings.TrimSpace(n.Name) == "" {
			return nil, &APIError{op: op, class: "unreadable response"}
		}
		states = append(states, State{ID: n.ID, Name: n.Name, Type: n.Type})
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

func (c *Client) FindLabels(ctx context.Context, teamID string, names []string) ([]Label, error) {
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
	if err := c.do(ctx, op, labelsQuery, map[string]any{"labels": labelFilter(unique)}, &data); err != nil {
		return nil, err
	}
	if data.IssueLabels == nil {
		return nil, &APIError{op: op, class: "unreadable response"}
	}
	if data.IssueLabels.PageInfo.HasNextPage {
		return nil, &APIError{op: op, class: "truncated"}
	}
	var labels []Label
	for _, n := range data.IssueLabels.Nodes {
		// A group label cannot be applied to an issue, and another team's label
		// is invisible to this team's issues: neither can satisfy a role.
		if n.IsGroup || strings.TrimSpace(n.Name) == "" {
			continue
		}
		label := Label{ID: n.ID, Name: n.Name}
		if n.Team != nil {
			if n.Team.ID != teamID {
				continue
			}
			label.TeamID = n.Team.ID
		}
		labels = append(labels, label)
	}
	return labels, nil
}

func (c *Client) CreateLabel(ctx context.Context, teamID, name string) (Label, error) {
	const op = "create Linear label"
	var data struct {
		IssueLabelCreate *struct {
			Success    bool `json:"success"`
			IssueLabel *struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Team *struct {
					ID string `json:"id"`
				} `json:"team"`
			} `json:"issueLabel"`
		} `json:"issueLabelCreate"`
	}
	input := map[string]any{"name": name, "teamId": teamID}
	if err := c.do(ctx, op, createLabelMutation, map[string]any{"input": input}, &data); err != nil {
		return Label{}, err
	}
	created := data.IssueLabelCreate
	if created == nil || !created.Success || created.IssueLabel == nil {
		return Label{}, &APIError{op: op, class: "not created"}
	}
	label := Label{ID: created.IssueLabel.ID, Name: created.IssueLabel.Name}
	if created.IssueLabel.Team != nil {
		label.TeamID = created.IssueLabel.Team.ID
	}
	return label, nil
}
