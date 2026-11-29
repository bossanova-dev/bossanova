package main

import (
	"context"

	repocli "github.com/recurser/boss/api/cli/repo"
	settingscli "github.com/recurser/boss/api/cli/settings"
	"github.com/recurser/boss/api/tui"
	"github.com/recurser/boss/api/tui/repos"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func newRepoGroup() *repocli.Group {
	return repocli.New(func(cmd *cobra.Command) (repocli.Client, error) {
		if remote := remoteURL(cmd); remote != "" {
			return newRemoteClient(cmd, remote)
		}
		return newDaemonClient(cmd)
	}, repocli.Options{
		Profile: func() (repocli.DaemonProfile, error) {
			p, err := currentDaemonProfile()
			return repocli.DaemonProfile{SettingsPath: p.SettingsPath, AppDataDir: p.AppDataDir, SocketPath: p.SocketPath}, err
		},
		CloudRemote: settingscli.NewCloudRemote,
		LaunchRepoAdd: func(cmd *cobra.Command, path string) error {
			return launchTUI(cmd, func(app *tui.App) {
				app.SetInitialView(ui.ViewRepoAdd)
				if path != "" {
					app.SetInitialRepoPath(path)
				}
			})
		},
	})
}

func isLocalProjectTransport(cmd *cobra.Command) bool {
	return remoteURL(cmd) == "" && hostDestination(cmd) == ""
}

type committedConfigApplier struct {
	applier *repocli.AddApplier
}

func newCommittedConfigApplier(cmd *cobra.Command) *committedConfigApplier {
	return &committedConfigApplier{applier: newRepoGroup().NewAddApplier(cmd)}
}

func wireCommittedConfigApplier(app *tui.App, cmd *cobra.Command) {
	if isLocalProjectTransport(cmd) {
		app.WithCommittedConfigApplier(newCommittedConfigApplier(cmd))
		app.WithLocalLinearLabels()
	}
}

func (a *committedConfigApplier) PreviewCommitted(ctx context.Context, repo *pb.Repo) (repos.CommittedConfigPreview, error) {
	p, err := a.applier.Preview(ctx, repo.GetLocalPath(), repo.GetDefaultBaseBranch())
	if err != nil {
		return repos.CommittedConfigPreview{}, err
	}
	return repos.CommittedConfigPreview{
		Found:             p.Found,
		HasWrites:         p.HasWrites,
		NeedsConfirmation: p.NeedsConfirmation,
		Source:            p.Source,
		Text:              p.Text,
	}, nil
}

func (a *committedConfigApplier) ApplyCommitted(ctx context.Context, repo *pb.Repo, shown repos.CommittedConfigPreview, confirmed bool) (string, error) {
	return a.applier.Apply(ctx, repo.GetLocalPath(), repo.GetDefaultBaseBranch(), repocli.AddPreview{
		Found:             shown.Found,
		HasWrites:         shown.HasWrites,
		NeedsConfirmation: shown.NeedsConfirmation,
		Source:            shown.Source,
		Text:              shown.Text,
	}, confirmed)
}
