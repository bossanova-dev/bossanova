package ghusage

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var graphQLRepositoryFieldPermissions = map[string]string{
	"__typename":                    "metadata",
	"id":                            "metadata",
	"databaseId":                    "metadata",
	"name":                          "metadata",
	"nameWithOwner":                 "metadata",
	"url":                           "metadata",
	"homepageUrl":                   "metadata",
	"sshUrl":                        "metadata",
	"description":                   "metadata",
	"descriptionHTML":               "metadata",
	"shortDescriptionHTML":          "metadata",
	"isPrivate":                     "metadata",
	"isArchived":                    "metadata",
	"isDisabled":                    "metadata",
	"isEmpty":                       "metadata",
	"isFork":                        "metadata",
	"isInOrganization":              "metadata",
	"isLocked":                      "metadata",
	"isMirror":                      "metadata",
	"isTemplate":                    "metadata",
	"isUserConfigurationRepository": "metadata",
	"visibility":                    "metadata",
	"createdAt":                     "metadata",
	"updatedAt":                     "metadata",
	"pushedAt":                      "metadata",
	"diskUsage":                     "metadata",
	"forkCount":                     "metadata",
	"stargazerCount":                "metadata",
	"hasIssuesEnabled":              "metadata",
	"hasProjectsEnabled":            "metadata",
	"hasWikiEnabled":                "metadata",
	"hasDiscussionsEnabled":         "metadata",
	"hasSponsorshipsEnabled":        "metadata",
	"owner":                         "metadata",
	"primaryLanguage":               "metadata",
	"languages":                     "metadata",
	"licenseInfo":                   "metadata",
	"repositoryTopics":              "metadata",
	"viewerPermission":              "metadata",
	"viewerCanAdminister":           "metadata",
	"mergeCommitAllowed":            "metadata",
	"rebaseMergeAllowed":            "metadata",
	"squashMergeAllowed":            "metadata",
	"autoMergeAllowed":              "metadata",
	"deleteBranchOnMerge":           "metadata",
	"allowUpdateBranch":             "metadata",
	"forkingAllowed":                "metadata",

	"pullRequest":  "pull_requests",
	"pullRequests": "pull_requests",
	"mergeQueue":   "pull_requests",

	"issue":              "issues",
	"issues":             "issues",
	"issueOrPullRequest": "issues",
	"label":              "issues",
	"labels":             "issues",
	"milestone":          "issues",
	"milestones":         "issues",

	"object":                "contents",
	"ref":                   "contents",
	"refs":                  "contents",
	"defaultBranchRef":      "contents",
	"release":               "contents",
	"releases":              "contents",
	"latestRelease":         "contents",
	"commitComments":        "contents",
	"branchProtectionRules": "contents",
	"rulesets":              "contents",
}

// graphQLNestedObjectFieldPermissions allowlists nested fields that open a
// selection set and records any additional permissions they cross into. Nil
// inherits the enclosing selection's permissions; unlisted nested object fields
// fail closed so unmapped traversals never receive an under-scoped token.
var graphQLNestedObjectFieldPermissions = map[string][]string{
	"nodes":            nil,
	"edges":            nil,
	"node":             nil,
	"pageInfo":         nil,
	"author":           nil,
	"authors":          nil,
	"user":             nil,
	"actor":            nil,
	"editor":           nil,
	"assignees":        nil,
	"participants":     nil,
	"languages":        nil,
	"primaryLanguage":  nil,
	"licenseInfo":      nil,
	"repositoryTopics": nil,
	"topic":            nil,

	"comments":          nil,
	"reviews":           nil,
	"reviewThreads":     nil,
	"reviewRequests":    nil,
	"requestedReviewer": nil,
	"files":             nil,
	"labels":            nil,
	"commits":           nil,
	"commit":            nil,
	"beforeCommit":      nil,
	"mergeCommit":       nil,
	"timelineItems":     nil,
	"entries":           nil,
	"contexts":          nil,

	"closingIssuesReferences": {"issues"},
	"milestone":               {"issues"},

	"baseRef":       {"contents"},
	"headRef":       {"contents"},
	"target":        {"contents"},
	"object":        {"contents"},
	"tree":          {"contents"},
	"file":          {"contents"},
	"blame":         {"contents"},
	"history":       {"contents"},
	"releaseAssets": {"contents"},

	"status":            {"statuses"},
	"context":           {"statuses"},
	"statusCheckRollup": {"checks", "statuses"},
	"checkSuite":        {"checks"},
	"checkSuites":       {"checks"},
	"checkRuns":         {"checks"},
	"workflowRun":       {"actions"},
	"workflow":          {"actions"},
}

var graphQLNestedScalarFieldPermissions = map[string][]string{
	"tarballUrl": {"contents"},
	"zipballUrl": {"contents"},
}

var graphQLNestedFragmentPermissions = map[string][]string{
	"CheckRun":                 {"checks"},
	"CheckSuite":               {"checks"},
	"StatusContext":            {"statuses"},
	"WorkflowRun":              {"actions"},
	"Workflow":                 {"actions"},
	"Issue":                    {"issues"},
	"Blob":                     {"contents"},
	"Tree":                     {"contents"},
	"Tag":                      {"contents"},
	"Ref":                      {"contents"},
	"PullRequest":              {"pull_requests"},
	"Commit":                   nil,
	"PullRequestCommit":        nil,
	"HeadRefForcePushedEvent":  nil,
	"ConvertToDraftEvent":      nil,
	"ReadyForReviewEvent":      nil,
	"IssueComment":             nil,
	"PullRequestReview":        nil,
	"PullRequestReviewComment": nil,
	"PullRequestReviewThread":  nil,
	"User":                     nil,
	"Bot":                      nil,
	"Mannequin":                nil,
}

type readQueryToken struct {
	text    string
	literal bool
}

// tokenizeReadQuery retains string values but prevents their contents from becoming syntax.
func tokenizeReadQuery(query string) ([]readQueryToken, bool) {
	var tokens []readQueryToken
	for i := 0; i < len(query); {
		c := query[i]
		if c == '#' {
			for i < len(query) && query[i] != '\n' {
				i++
			}
			continue
		}
		if c == ',' || unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		if c == '"' {
			value, next, ok := readQueryString(query, i)
			if !ok {
				return nil, false
			}
			tokens = append(tokens, readQueryToken{text: value, literal: true})
			i = next
			continue
		}
		if readQueryNameByte(c) {
			start := i
			i++
			for i < len(query) && readQueryNameByte(query[i]) {
				i++
			}
			tokens = append(tokens, readQueryToken{text: query[start:i]})
			continue
		}
		if !strings.ContainsRune("{}():!$[]=@.-", rune(c)) {
			return nil, false
		}
		tokens = append(tokens, readQueryToken{text: string(c)})
		i++
	}
	return tokens, true
}

type readQueryScanner struct {
	tokens []readQueryToken
	pos    int
}

func (s *readQueryScanner) peek() string {
	if s.pos >= len(s.tokens) || s.tokens[s.pos].literal {
		return ""
	}
	return s.tokens[s.pos].text
}

func (s *readQueryScanner) take(text string) bool {
	if s.peek() != text {
		return false
	}
	s.pos++
	return true
}

// skipGroup checks delimiter balance for variable, argument, and input-object groups.
func (s *readQueryScanner) skipGroup() bool {
	end := map[string]string{"{": "}", "(": ")", "[": "]"}[s.peek()]
	if end == "" {
		return false
	}
	s.pos++
	for s.pos < len(s.tokens) {
		if s.take(end) {
			return true
		}
		switch s.peek() {
		case "{", "(", "[":
			if !s.skipGroup() {
				return false
			}
		case "}", ")", "]":
			return false
		default:
			s.pos++
		}
	}
	return false
}

func classifyGraphQLRead(fields map[string]string, env ReadEnv) ReadRoute {
	tokens, ok := tokenizeReadQuery(fields["query"])
	if !ok || len(tokens) == 0 {
		return readRefusal("not_single_repo")
	}
	s := readQueryScanner{tokens: tokens}
	if s.peek() == "mutation" || s.peek() == "subscription" {
		return readRefusal("not_read")
	}
	if s.take("query") {
		if s.peek() != "(" && s.peek() != "{" {
			s.pos++
		}
		if s.peek() == "(" && !s.skipGroup() {
			return readRefusal("not_single_repo")
		}
	}
	if !s.take("{") {
		return readRefusal("not_single_repo")
	}
	repo, seen := "", false
	permSet := map[string]struct{}{}
	for s.pos < len(s.tokens) && s.peek() != "}" {
		target, ok := s.repository(fields, env, permSet)
		if !ok || seen && target != repo {
			return readRefusal("not_single_repo")
		}
		repo, seen = target, true
	}
	if !seen || len(permSet) == 0 || !s.take("}") || s.pos != len(tokens) {
		return readRefusal("not_single_repo")
	}
	perms := make([]string, 0, len(permSet))
	for perm := range permSet {
		perms = append(perms, perm)
	}
	slices.Sort(perms)
	return ReadRoute{Routable: true, Repo: repo, Reason: "installation", Permissions: perms}
}

func (s *readQueryScanner) repository(fields map[string]string, env ReadEnv, perms map[string]struct{}) (string, bool) {
	name := s.peek()
	s.pos++
	if s.take(":") {
		name = s.peek()
		s.pos++
	}
	if name != "repository" || !s.take("(") {
		return "", false
	}
	values := map[string]string{}
	for s.pos < len(s.tokens) && s.peek() != ")" {
		key := s.peek()
		s.pos++
		if (key != "owner" && key != "name") || !s.take(":") {
			return "", false
		}
		if _, exists := values[key]; exists {
			return "", false
		}
		if s.take("$") {
			variable := s.peek()
			s.pos++
			value, exists := fields[variable]
			// Typed fields beginning with @ read local files; do not guess their contents.
			if !exists || strings.HasPrefix(value, "@") {
				return "", false
			}
			values[key] = value
		} else {
			if s.pos >= len(s.tokens) || !s.tokens[s.pos].literal {
				return "", false
			}
			values[key] = s.tokens[s.pos].text
			s.pos++
		}
	}
	if !s.take(")") || !s.skipDirectives() || !s.collectRepositoryPermissions(perms) {
		return "", false
	}
	owner, ownerOK := values["owner"]
	name, nameOK := values["name"]
	if !ownerOK || !nameOK {
		return "", false
	}
	repo := owner + "/" + name
	if repo == "{owner}/{repo}" {
		repo = env.GHRepo
	}
	route := routeRepository(repo)
	return route.Repo, route.Routable
}

func isGraphQLName(name string) bool {
	if name == "" {
		return false
	}
	c := name[0]
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func (s *readQueryScanner) skipDirectives() bool {
	for s.take("@") {
		if !isGraphQLName(s.peek()) {
			return false
		}
		s.pos++
		if s.peek() == "(" && !s.skipGroup() {
			return false
		}
	}
	return true
}

func (s *readQueryScanner) collectRepositoryPermissions(perms map[string]struct{}) bool {
	if !s.take("{") {
		return false
	}
	seenField := false
	for s.pos < len(s.tokens) && s.peek() != "}" {
		if !s.collectRepositorySelection(perms) {
			return false
		}
		seenField = true
	}
	return seenField && s.take("}")
}

func (s *readQueryScanner) readFieldName() (string, bool) {
	name := s.peek()
	if !isGraphQLName(name) {
		return "", false
	}
	s.pos++
	if s.take(":") {
		name = s.peek()
		if !isGraphQLName(name) {
			return "", false
		}
		s.pos++
	}
	return name, true
}

func addPermissions(dst map[string]struct{}, extra []string) {
	for _, perm := range extra {
		dst[perm] = struct{}{}
	}
}

func (s *readQueryScanner) collectRepositorySelection(perms map[string]struct{}) bool {
	if s.take(".") {
		return s.collectInlineFragmentPermissions(perms)
	}
	name, ok := s.readFieldName()
	if !ok {
		return false
	}
	perm, ok := graphQLRepositoryFieldPermissions[name]
	if !ok {
		return false
	}
	perms[perm] = struct{}{}
	if s.peek() == "(" && !s.skipGroup() {
		return false
	}
	if !s.skipDirectives() {
		return false
	}
	if s.peek() == "{" && !s.collectNestedPermissions(perms) {
		return false
	}
	return true
}

func (s *readQueryScanner) collectInlineFragmentPermissions(perms map[string]struct{}) bool {
	for range 2 {
		if !s.take(".") {
			return false
		}
	}
	if s.take("on") {
		if s.peek() != "Repository" {
			return false
		}
		s.pos++
	} else if s.peek() != "@" && s.peek() != "{" {
		return false
	}
	return s.skipDirectives() && s.collectRepositoryPermissions(perms)
}

func (s *readQueryScanner) collectNestedPermissions(perms map[string]struct{}) bool {
	if !s.take("{") {
		return false
	}
	seenField := false
	for s.pos < len(s.tokens) && s.peek() != "}" {
		if !s.collectNestedSelection(perms) {
			return false
		}
		seenField = true
	}
	return seenField && s.take("}")
}

func (s *readQueryScanner) collectNestedSelection(perms map[string]struct{}) bool {
	if s.take(".") {
		return s.collectNestedInlineFragment(perms)
	}
	name, ok := s.readFieldName()
	if !ok {
		return false
	}
	if s.peek() == "(" && !s.skipGroup() {
		return false
	}
	if !s.skipDirectives() {
		return false
	}
	if s.peek() == "{" {
		extra, known := graphQLNestedObjectFieldPermissions[name]
		if !known {
			return false
		}
		addPermissions(perms, extra)
		return s.collectNestedPermissions(perms)
	}
	addPermissions(perms, graphQLNestedScalarFieldPermissions[name])
	return true
}

func (s *readQueryScanner) collectNestedInlineFragment(perms map[string]struct{}) bool {
	for range 2 {
		if !s.take(".") {
			return false
		}
	}
	if s.take("on") {
		typeName := s.peek()
		if !isGraphQLName(typeName) {
			return false
		}
		extra, known := graphQLNestedFragmentPermissions[typeName]
		if !known {
			return false
		}
		addPermissions(perms, extra)
		s.pos++
	} else if s.peek() != "@" && s.peek() != "{" {
		return false
	}
	return s.skipDirectives() && s.collectNestedPermissions(perms)
}

// readQueryNameByte also accepts numeric tokens in nested argument lists.
func readQueryNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func readQueryString(query string, start int) (string, int, bool) {
	for i := start + 1; i < len(query); i++ {
		if query[i] == '\\' {
			i++
			continue
		}
		if query[i] != '"' {
			continue
		}
		value, err := strconv.Unquote(query[start : i+1])
		return value, i + 1, err == nil
	}
	return "", 0, false
}
