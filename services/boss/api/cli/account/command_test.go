package account

import (
	"bytes"
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type listCommandClient struct {
	Client
	stub *accountLSStub
}

func (c listCommandClient) ListAgentAccounts(ctx context.Context, provider string, refresh bool) ([]*pb.AgentAccount, error) {
	return c.stub.ListAgentAccounts(ctx, provider, refresh)
}

func TestNewKeepsClientFactoriesIndependent(t *testing.T) {
	first := &accountLSStub{accounts: []*pb.AgentAccount{{Id: "first-account"}}}
	second := &accountLSStub{accounts: []*pb.AgentAccount{{Id: "second-account"}}}
	var firstOutput, secondOutput bytes.Buffer
	firstCalls, secondCalls := 0, 0
	firstCmd := New(func(cmd *cobra.Command) (Client, error) {
		firstCalls++
		if cmd.Name() != "ls" {
			t.Fatalf("factory received %q", cmd.Name())
		}
		return listCommandClient{stub: first}, nil
	}, nil, nil, nil, nil)
	secondCmd := New(func(cmd *cobra.Command) (Client, error) {
		secondCalls++
		return listCommandClient{stub: second}, nil
	}, nil, nil, nil, nil)
	firstCmd.SetOut(&firstOutput)
	secondCmd.SetOut(&secondOutput)
	firstCmd.SetArgs([]string{"ls", "--json", "--provider", "claude", "--refresh"})
	secondCmd.SetArgs([]string{"ls", "--json", "--provider", "codex"})
	if err := firstCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if err := secondCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if firstCalls != 1 || secondCalls != 1 {
		t.Fatalf("factory calls: first=%d second=%d", firstCalls, secondCalls)
	}
	if first.provider != "claude" || !first.refresh || second.provider != "codex" || second.refresh {
		t.Fatalf("flags crossed command groups: first=%+v second=%+v", first, second)
	}
	if !strings.Contains(firstOutput.String(), "first-account") || strings.Contains(firstOutput.String(), "second-account") {
		t.Fatalf("first group output: %s", &firstOutput)
	}
	if !strings.Contains(secondOutput.String(), "second-account") || strings.Contains(secondOutput.String(), "first-account") {
		t.Fatalf("second group output: %s", &secondOutput)
	}
}

func TestAccountLSProviderHelpMatchesAdd_Accounts_AC262201(t *testing.T) {
	runHelp := func(subcommand string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := New(nil, nil, nil, nil, nil)
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{subcommand, "--help"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%s --help failed: %v", subcommand, err)
		}
		return out.String()
	}

	lsHelp := runHelp("ls")
	addHelp := runHelp("add")

	const wantLSUsage = "Filter by provider (antigravity|claude|codex|grok)"
	if !strings.Contains(lsHelp, wantLSUsage) {
		t.Fatalf("ls --help missing %q:\n%s", wantLSUsage, lsHelp)
	}

	lsProviders := providerFlagChoices(t, "ls", lsHelp)
	addProviders := providerFlagChoices(t, "add", addHelp)
	if lsProviders != addProviders {
		t.Fatalf("ls --provider choices %q != add --provider choices %q", lsProviders, addProviders)
	}
}

func providerFlagChoices(t *testing.T, subcommand, help string) string {
	t.Helper()
	for _, line := range strings.Split(help, "\n") {
		if !strings.Contains(line, "--provider") {
			continue
		}
		start := strings.IndexByte(line, '(')
		if start == -1 {
			continue
		}
		rest := line[start+1:]
		end := strings.IndexByte(rest, ')')
		if end == -1 {
			continue
		}
		return rest[:end]
	}
	t.Fatalf("could not find parenthesized provider list in %s --help:\n%s", subcommand, help)
	return ""
}
