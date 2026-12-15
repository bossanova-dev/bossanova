package account

import (
	"context"
	"fmt"
	"strings"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/boss/api/cli/devices"
	"github.com/spf13/cobra"
)

func (g *group) devicesCommand() *cobra.Command {
	root := devices.Deprecated("devices", "boss account devices", func(cmd *cobra.Command) (devices.ListClient, error) {
		c, err := g.newClient(cmd)
		if err != nil {
			return nil, err
		}
		d, ok := c.(devices.ListClient)
		if !ok {
			return nil, fmt.Errorf("device roster requires a local daemon client")
		}
		return d, nil
	})
	for _, command := range root.Commands() {
		if command.Name() == "revoke" {
			command.Use = "revoke <daemon-id>"
			command.Short = "Revoke a legacy credential device and its roster entry, if present"
			command.Args = cobra.ExactArgs(1)
			command.RunE = g.runCredentialRevoke
		}
	}
	request := &cobra.Command{Use: "request", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		return fmt.Errorf("boss account devices request is deprecated; use boss devices request")
	}}
	request.Flags().Bool("json", false, "Deprecated")
	pin := &cobra.Command{Use: "pin [daemon-id]", Short: "Confirm a roster member’s credential key; no argument shows this daemon’s fingerprint", Args: cobra.MaximumNArgs(1), RunE: g.runCredentialPin}
	pin.Flags().String("fingerprint", "", "Fingerprint checked on the target daemon with boss account devices pin")
	pin.Flags().Bool("renew", false, "Renew this roster member’s expired credential enrollment window")
	root.AddCommand(request, pin)
	return root
}

type credentialPinClient interface {
	devices.ListClient
	RenewAgentCredentialDeviceEnrollment(context.Context) (*pb.RenewAgentCredentialDeviceEnrollmentResponse, error)
	GetAgentCredentialDeviceStatus(context.Context) (*pb.GetAgentCredentialDeviceStatusResponse, error)
	ListAgentCredentialDevices(context.Context) (*pb.ListAgentCredentialDevicesResponse, error)
	ApproveAgentCredentialDevice(context.Context, *pb.ApproveAgentCredentialDeviceRequest) error
}

func (g *group) runCredentialPin(cmd *cobra.Command, args []string) error {
	fingerprint, _ := cmd.Flags().GetString("fingerprint")
	renew, _ := cmd.Flags().GetBool("renew")
	if renew && len(args) > 0 {
		return fmt.Errorf("--renew runs on the affected machine without a daemon id")
	}
	if len(args) > 0 && strings.TrimSpace(fingerprint) == "" {
		return fmt.Errorf("--fingerprint is required; run boss account devices pin on the target daemon and compare it out of band")
	}
	c, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	client, ok := c.(credentialPinClient)
	if !ok {
		return fmt.Errorf("credential pin recovery requires a local daemon client")
	}
	if len(args) == 0 {
		return showCredentialPin(cmd, client, renew)
	}
	response, err := client.ListAgentCredentialDevices(cmd.Context())
	if err != nil {
		return err
	}
	for _, device := range response.GetDevices() {
		if device.GetDaemonId() == args[0] {
			return confirmCredentialPin(cmd.Context(), client, device, fingerprint)
		}
	}
	return fmt.Errorf("credential device not found")
}

func showCredentialPin(cmd *cobra.Command, client credentialPinClient, renew bool) error {
	var device *pb.AgentCredentialDevice
	if renew {
		roster, err := client.ListRosterDevices(cmd.Context())
		if err != nil {
			return err
		}
		if roster.GetMembershipStatus() != "member" {
			return fmt.Errorf("this machine is not on the device roster yet; approve it in Devices on a device you already use (TUI, Mac app or web), then renew credential enrollment")
		}
		response, err := client.RenewAgentCredentialDeviceEnrollment(cmd.Context())
		if err != nil {
			return err
		}
		device = response.GetDevice()
	} else {
		response, err := client.GetAgentCredentialDeviceStatus(cmd.Context())
		if err != nil {
			return err
		}
		device = response.GetDevice()
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Daemon: %s\nStatus: %s\nCredential fingerprint: %s\n", device.GetDaemonId(), device.GetStatus(), device.GetFingerprint())
	return err
}

func confirmCredentialPin(ctx context.Context, client credentialPinClient, device *pb.AgentCredentialDevice, fingerprint string) error {
	switch device.GetStatus() {
	case "enrolled":
	case "pending":
		if err := requireCredentialPinRoster(ctx, client, device); err != nil {
			return err
		}
	default:
		return fmt.Errorf("run boss account devices pin --renew on the affected roster member before confirming its credential fingerprint")
	}
	return client.ApproveAgentCredentialDevice(ctx, &pb.ApproveAgentCredentialDeviceRequest{DaemonId: device.GetDaemonId(), Fingerprint: fingerprint})
}

func requireCredentialPinRoster(ctx context.Context, client devices.ListClient, device *pb.AgentCredentialDevice) error {
	roster, err := client.ListRosterDevices(ctx)
	if err != nil {
		return err
	}
	id, err := core.DeviceID(device.GetIdentityPublicKey())
	if err != nil {
		return err
	}
	if roster.GetMembershipStatus() == "member" {
		for _, member := range roster.GetDevices() {
			if member.GetDeviceId() == id && member.GetIsActive() {
				return nil
			}
		}
	}
	return fmt.Errorf("that machine is not on the device roster yet; approve it in Devices on a device you already use (TUI, Mac app or web) before confirming credential enrollment")
}

func (g *group) runCredentialRevoke(cmd *cobra.Command, args []string) error {
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	revoker, ok := client.(interface {
		RevokeAgentCredentialDevice(context.Context, *pb.RevokeAgentCredentialDeviceRequest) error
	})
	if !ok {
		return fmt.Errorf("credential revocation requires a local daemon client")
	}
	if err := revoker.RevokeAgentCredentialDevice(cmd.Context(), &pb.RevokeAgentCredentialDeviceRequest{DaemonId: args[0]}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Revoked credential device %s\n", args[0])
	return err
}
