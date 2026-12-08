package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/protobuf/encoding/protojson"
)

var repoSetupProtoJSON = protojson.MarshalOptions{
	UseProtoNames:     true,
	EmitDefaultValues: true,
}

func (g *Group) runInitShow(cmd *cobra.Command, show, asJSON bool, dir string) error {
	if !show {
		return errors.New("--json can only be used with --show or --setup-pr")
	}
	if err := validateInitProjectionFlags(cmd, "show"); err != nil {
		return err
	}

	repoDir, err := resolveInitShowDir(dir)
	if err != nil {
		return err
	}
	ctx := commandContext(cmd)
	main, err := MainCheckout(ctx, repoDir)
	if err != nil {
		return err
	}
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	repo, err := FindInitRepo(ctx, client, main)
	if err != nil {
		return err
	}
	if repo == nil {
		return errors.New("not registered; run `boss repo add` or `boss init --register`")
	}

	resp, err := client.GetRepoSetup(ctx, repo.GetId())
	if err != nil {
		return err
	}
	if resp == nil {
		resp = &pb.GetRepoSetupResponse{}
	}

	if asJSON {
		b, err := marshalRepoSetupJSON(resp)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(b)
		return err
	}
	_, err = io.WriteString(cmd.OutOrStdout(), renderRepoSetupText(resp))
	return err
}

func validateInitProjectionFlags(cmd *cobra.Command, mode string, allowed ...string) error {
	var disallowed []string
	inherited := cmd.InheritedFlags()
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if inherited.Lookup(f.Name) != nil {
			return
		}
		switch f.Name {
		case mode, "json", "dir", "help":
			return
		default:
			if !slices.Contains(allowed, f.Name) {
				disallowed = append(disallowed, "--"+f.Name)
			}
		}
	})
	if len(disallowed) > 0 {
		return fmt.Errorf("--%s cannot be combined with %s", mode, strings.Join(disallowed, ", "))
	}
	return nil
}

func resolveInitShowDir(dir string) (string, error) {
	repoDir := dir
	if repoDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve working directory: %w", err)
		}
		repoDir = wd
	}
	absDir, err := filepath.Abs(repoDir)
	if err != nil {
		return "", fmt.Errorf("resolve --dir: %w", err)
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return "", fmt.Errorf("cannot access %s: %w", absDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--dir must be a directory: %s", absDir)
	}
	return absDir, nil
}

func marshalRepoSetupJSON(resp *pb.GetRepoSetupResponse) ([]byte, error) {
	if resp == nil {
		resp = &pb.GetRepoSetupResponse{}
	}
	raw, err := repoSetupProtoJSON.Marshal(resp)
	if err != nil {
		return nil, fmt.Errorf("marshal repo setup: %w", err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, fmt.Errorf("indent repo setup: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func renderRepoSetupText(resp *pb.GetRepoSetupResponse) string {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	for _, f := range resp.GetFields() {
		if f == nil {
			continue
		}
		key := sanitizeSingleLine(f.GetKey())
		val := repoSetupDisplayValue(f)
		src := repoSetupSourceLabel(f)
		_, _ = fmt.Fprintf(tw, "%s\t%s\t(%s)\n", key, val, src)
	}
	_ = tw.Flush()
	return buf.String()
}

func repoSetupDisplayValue(f *pb.RepoSetupField) string {
	if strings.TrimSpace(f.GetErrorMessage()) != "" {
		msg := sanitizeSingleLine(f.GetErrorMessage())
		if msg == "" {
			return "error"
		}
		if strings.HasPrefix(strings.ToLower(msg), "error:") {
			return msg
		}
		return "error: " + msg
	}
	return sanitizeSingleLine(f.GetValue())
}

func repoSetupSourceLabel(f *pb.RepoSetupField) string {
	if strings.TrimSpace(f.GetErrorMessage()) != "" {
		return "error"
	}
	switch f.GetSource() {
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT:
		return "default"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED:
		return "detected"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG:
		return "skills config"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS:
		return "repo settings"
	case pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS:
		return "cron jobs"
	default:
		return "unknown"
	}
}

var terminalEscapeRE = regexp.MustCompile(
	"\x1b(?:\\[[0-9;?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\|$)|[PX^_][^\x1b]*(?:\x1b\\\\|$)|[@-Z\\\\-_])" +
		"|\u009b[0-9;?]*[ -/]*[@-~]" +
		"|\u009d[^\x07\x1b\u009c]*(?:\x07|\x1b\\\\|\u009c|$)",
)

func sanitizeSingleLine(s string) string {
	s = terminalEscapeRE.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	pendingSpace := false
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || r == '\v' || r == '\f' || r == '\u2028' || r == '\u2029':
			if b.Len() > 0 {
				pendingSpace = true
			}
		case r == utf8.RuneError || !unicode.IsPrint(r):
			continue
		case r == ' ':
			if b.Len() > 0 {
				pendingSpace = true
			}
		default:
			if pendingSpace {
				b.WriteByte(' ')
				pendingSpace = false
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
