package main

import (
	"os"

	"github.com/recurser/boss/api/cli/daemon"
	settingscli "github.com/recurser/boss/api/cli/settings"
	daemonrpc "github.com/recurser/boss/internal/adapter/daemonrpc"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newDaemonGroup() *daemon.Group {
	return daemon.New(func(*cobra.Command) (daemon.Client, error) {
		socket, err := daemonrpc.DefaultSocketPath()
		if err != nil {
			return nil, err
		}
		return daemonrpc.NewLocal(socket), nil
	}, func(cmd *cobra.Command) (daemon.CloudClient, error) {
		return settingscli.NewCloudRemote(cmd, daemon.ErrNotLoggedIn)
	}, func() bool { return term.IsTerminal(int(os.Stdin.Fd())) })
}
func daemonInstallSettingsLine() string { return daemon.InstallSettingsLine() }
func restartReachableDaemonForSettingsReload(socket string) error {
	return newDaemonGroup().RestartReachableForSettingsReload(socket)
}
func restartDaemonAfterUpgrade() error              { return newDaemonGroup().RestartAfterUpgrade() }
func currentDaemonProfile() (daemon.Profile, error) { return newDaemonGroup().CurrentProfile() }
