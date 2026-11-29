package main

import (
	"testing"

	"github.com/recurser/boss/api/tui"
	"github.com/spf13/cobra"
)

func TestIsLocalProjectTransport(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cmd    func(*testing.T) *cobra.Command
		socket string
		want   bool
	}{
		{name: "local", cmd: func(*testing.T) *cobra.Command { return &cobra.Command{Use: "boss"} }, want: true},
		{name: "local with BOSS_SOCKET", cmd: func(*testing.T) *cobra.Command { return &cobra.Command{Use: "boss"} }, socket: "/tmp/boss.sock", want: true},
		{name: "remote", cmd: remoteTestCommand, want: false},
		{name: "host", cmd: hostTestCommand, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BOSS_SOCKET", tc.socket)
			if got := isLocalProjectTransport(tc.cmd(t)); got != tc.want {
				t.Fatalf("isLocalProjectTransport() = %v, want %v", got, tc.want)
			}
			app := tui.NewApp(nil, nil)
			wireCommittedConfigApplier(&app, tc.cmd(t))
		})
	}
}
