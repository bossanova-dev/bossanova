package devices

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"

	"github.com/recurser/boss/internal/recoveryflow"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

func (g *group) recoveryCommands() (*cobra.Command, *cobra.Command) {
	recovery := &cobra.Command{Use: "recovery", Short: "Set up or verify your private recovery phrase"}
	recovery.AddCommand(&cobra.Command{Use: "setup", Short: "Show a new recovery phrase once (replaces any previous key)", Args: cobra.NoArgs, RunE: g.setupRecovery}, &cobra.Command{Use: "verify", Short: "Check your phrase against the current recovery key", Args: cobra.NoArgs, RunE: g.verifyRecovery})
	recover := &cobra.Command{Use: "recover", Short: "Add this fresh daemon using your recovery phrase", Args: cobra.NoArgs, RunE: g.recoverDevice}
	recover.Flags().String("label", "", "Label for the recovered daemon")
	return recovery, recover
}

func (g *group) setupRecovery(cmd *cobra.Command, _ []string) error {
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return formatRosterUpgradeError(cmd, recoveryflow.Run(cmd.Context(), cmd.OutOrStdout(), recoveryflow.TerminalReader(cmd.InOrStdin(), cmd.OutOrStdout()), client))
}

func (g *group) verifyRecovery(cmd *cobra.Command, _ []string) error {
	key, err := readRecoveryKey(cmd)
	if err != nil {
		return err
	}
	defer clear(key)
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	roster, err := client.ListRosterDevices(cmd.Context())
	if err != nil {
		return formatRosterUpgradeError(cmd, err)
	}
	if err = matchesRecoveryKey(key, roster); err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "Recovery phrase matches the current recovery key.")
	return err
}

func (g *group) recoverDevice(cmd *cobra.Command, _ []string) error {
	key, err := readRecoveryKey(cmd)
	if err != nil {
		return err
	}
	defer clear(key)
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	roster, err := client.ListRosterDevices(cmd.Context())
	if err != nil {
		return formatRosterUpgradeError(cmd, err)
	}
	if err = matchesRecoveryKey(key, roster); err != nil {
		return err
	}
	label, _ := cmd.Flags().GetString("label")
	prepared, err := client.PrepareRecoveryAdd(cmd.Context(), &pb.PrepareRecoveryAddRequest{Label: label})
	if err != nil {
		return formatRosterUpgradeError(cmd, err)
	}
	entry, err := core.Decode(prepared.Entry)
	if err != nil {
		return errors.New("daemon returned an invalid recovery add")
	}
	id, err := core.DeviceID(entry.SigningPub)
	if err != nil || entry.Kind != core.KindAdd || entry.Signer != core.RecoverySigner || entry.DeviceKind != core.DeviceKindDaemon || entry.DeviceID != roster.OwnDeviceId || entry.DeviceID != id {
		return errors.New("daemon returned a recovery entry for another device or operation")
	}
	signature := ed25519.Sign(key, prepared.Entry)
	if err = client.SubmitRecoveryAdd(cmd.Context(), &pb.SubmitRecoveryAddRequest{Entry: prepared.Entry, Signature: signature}); err != nil {
		return formatRosterUpgradeError(cmd, err)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), "This daemon joined your verified device roster. It can now approve other devices.")
	return err
}

func matchesRecoveryKey(key ed25519.PrivateKey, roster *pb.ListRosterDevicesResponse) error {
	if !roster.HasRecoveryKey || !bytes.Equal(ed25519.PublicKey(key[ed25519.SeedSize:]), roster.RecoveryPublicKey) {
		return errors.New("phrase does not match the current recovery key")
	}
	return nil
}
func readRecoveryKey(cmd *cobra.Command) (ed25519.PrivateKey, error) {
	input, err := readRecoveryInput(cmd, "Recovery phrase (input hidden): ")
	if err != nil {
		return nil, err
	}
	defer clear(input)
	seed, err := core.DecodeRecoveryPhrase(string(input))
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	return ed25519.NewKeyFromSeed(seed), nil
}
func readRecoveryInput(cmd *cobra.Command, prompt string) ([]byte, error) {
	return recoveryflow.TerminalReader(cmd.InOrStdin(), cmd.OutOrStdout())(prompt, true)
}
