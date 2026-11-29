package session

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/spf13/cobra"
)

type prSignOffsOptions struct {
	repo   string
	asJSON bool
	now    func() time.Time
}

type prSignOffsJSON struct {
	SignOffs []prSignOffRowJSON `json:"sign_offs"`
}

type prSignOffRowJSON struct {
	PR             int32    `json:"pr"`
	Repo           string   `json:"repo,omitempty"`
	SessionID      string   `json:"session_id"`
	Title          string   `json:"title"`
	Park           string   `json:"park"`
	ParkLabel      string   `json:"park_label,omitempty"`
	Asks           []string `json:"asks,omitempty"`
	ParkCodes      []string `json:"park_codes,omitempty"`
	Since          string   `json:"since,omitempty"`
	Wait           string   `json:"wait"`
	WaitSeconds    int64    `json:"wait_seconds,omitempty"`
	ApproveCommand string   `json:"approve_command"`
}

func (g *Group) prSignOffsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sign-offs",
		Short: "List PRs waiting for your sign-off",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
			repo, _ := cmd.Flags().GetString("repo")
			c, err := g.newClient(cmd)
			if err != nil {
				return cliutil.EmitJSONFailure(cmd, asJSON, err)
			}
			return prSignOffs(cmd.Context(), cmd, c, prSignOffsOptions{
				repo:   strings.TrimSpace(repo),
				asJSON: asJSON,
				now:    time.Now,
			})
		},
	}
	cmd.Flags().String("repo", "", "Repository as owner/repo, to filter to one repository")
	cmd.Flags().Bool(cliutil.JSONFlagName, false, "Emit a stable JSON envelope instead of human-readable text")
	return cmd
}

func prSignOffs(ctx context.Context, cmd *cobra.Command, c prSessionLister, opts prSignOffsOptions) error {
	nowFn := opts.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	sessions, err := c.ListSessions(ctx, &pb.ListSessionsRequest{}, rpc.SessionReadOptions{})
	if err != nil {
		return cliutil.EmitJSONFailure(cmd, opts.asJSON, fmt.Errorf("list sessions: %w", err))
	}

	matched := collectSignOffSessions(sessions, opts.repo)
	rows := make([]prSignOffRowJSON, 0, len(matched))
	for _, s := range matched {
		rows = append(rows, buildSignOffRow(s, now))
	}

	if opts.asJSON {
		return cliutil.EmitJSON(cmd, prSignOffsJSON{SignOffs: rows})
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No PRs wait for your sign-off.")
		return err
	}
	renderSignOffsTable(cmd, rows)
	return nil
}

func collectSignOffSessions(sessions []*pb.Session, repo string) []*pb.Session {
	var matched []*pb.Session
	for _, s := range sessions {
		if s == nil || s.GetArchivedAt() != nil {
			continue
		}
		if s.GetAttention().GetKind() != pb.AttentionKind_ATTENTION_KIND_REVIEW {
			continue
		}
		if repo != "" && !strings.EqualFold(vcs.RepoSlug(s.GetRepoOriginUrl()), repo) {
			continue
		}
		matched = append(matched, s)
	}
	slices.SortFunc(matched, compareSignOffSessions)
	return matched
}

func compareSignOffSessions(a, b *pb.Session) int {
	aSince, aOK := signOffSince(a.GetAttention())
	bSince, bOK := signOffSince(b.GetAttention())
	if aOK != bOK {
		if aOK {
			return -1
		}
		return 1
	}
	if aOK {
		if c := aSince.Compare(bSince); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(a.GetPrNumber(), b.GetPrNumber()); c != 0 {
		return c
	}
	return cmp.Compare(a.GetId(), b.GetId())
}

func signOffSince(att *pb.SessionAttention) (time.Time, bool) {
	ts := att.GetSince()
	if ts == nil || !ts.IsValid() {
		return time.Time{}, false
	}
	t := ts.AsTime()
	if t.IsZero() {
		return time.Time{}, false
	}
	return t, true
}

func buildSignOffRow(s *pb.Session, now time.Time) prSignOffRowJSON {
	att := s.GetAttention()
	pr := s.GetPrNumber()
	row := prSignOffRowJSON{
		PR:        pr,
		Repo:      strings.ToLower(vcs.RepoSlug(s.GetRepoOriginUrl())),
		SessionID: s.GetId(),
		Title:     signOffTitle(s),
		Park:      signOffPark(att),
		ParkLabel: strings.TrimSpace(att.GetParkLabel()),
		Asks:      append([]string(nil), att.GetAsks()...),
		ParkCodes: append([]string(nil), att.GetParkCodes()...),
	}
	row.ApproveCommand = approveCommand(pr, row.Repo)
	if since, ok := signOffSince(att); ok {
		row.Since = cliutil.Rfc3339OrEmpty(att.GetSince())
		d := now.Sub(since)
		row.Wait = formatWaitDuration(d)
		if d > 0 {
			row.WaitSeconds = int64(d / time.Second)
		}
	}
	return row
}

func approveCommand(pr int32, repo string) string {
	if pr <= 0 {
		return ""
	}
	if repo == "" || containsControlChar(repo) {
		return fmt.Sprintf("boss pr approve %d", pr)
	}
	return fmt.Sprintf("boss pr approve %d --repo %s", pr, shellQuoteRepo(repo))
}

func containsControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func shellQuoteRepo(s string) string {
	if s == "" {
		return "''"
	}
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' || r == '.' || r == '/' || r == '-':
		default:
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

func signOffTitle(s *pb.Session) string {
	if title := strings.TrimSpace(s.GetTitle()); title != "" {
		return title
	}
	if branch := strings.TrimSpace(s.GetBranchName()); branch != "" {
		return branch
	}
	return s.GetId()
}

func signOffPark(att *pb.SessionAttention) string {
	if label := strings.TrimSpace(att.GetParkLabel()); label != "" {
		return label
	}
	if asks := nonEmptyTrimmed(att.GetAsks()); len(asks) > 0 {
		return strings.Join(asks, ", ")
	}
	if codes := att.GetParkCodes(); len(codes) > 0 {
		if cats := attention.ParkCategories(codes); len(cats) > 0 {
			return strings.Join(cats, ", ")
		}
		if raw := nonEmptyTrimmed(codes); len(raw) > 0 {
			return strings.Join(raw, ", ")
		}
	}
	return strings.TrimSpace(att.GetSentence())
}

func nonEmptyTrimmed(items []string) []string {
	var out []string
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func formatWaitDuration(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	mins := int(d / time.Minute)
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if hours < 24 {
		if remMins == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, remMins)
	}
	days := hours / 24
	remHours := hours % 24
	if remHours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd %dh", days, remHours)
}

func renderSignOffsTable(cmd *cobra.Command, rows []prSignOffRowJSON) {
	tableRows := make([][]string, 0, len(rows))
	for _, row := range rows {
		prCell := "-"
		if row.PR > 0 {
			prCell = fmt.Sprintf("#%d", row.PR)
		}
		tableRows = append(tableRows, []string{
			prCell,
			cliutil.OrDash(row.Title),
			cliutil.OrDash(row.Park),
			cliutil.OrDash(row.Wait),
			cliutil.OrDash(row.ApproveCommand),
		})
	}
	cliutil.RenderCLITable(cmd, []string{"PR", "TITLE", "PARK", "WAIT", "APPROVE"}, tableRows)
}
