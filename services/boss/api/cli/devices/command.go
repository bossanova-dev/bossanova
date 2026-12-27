package devices

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/boss/internal/recoveryflow"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type Client interface {
	rosterClient
	joinClient
	recoveryClient
}

type rosterClient interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
	RevokeRosterDevice(context.Context, *pb.RevokeRosterDeviceRequest) error
	TrustRosterReset(context.Context, *pb.TrustRosterResetRequest) (*pb.TrustRosterResetResponse, error)
}

type joinClient interface {
	ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error)
	RequestDeviceJoin(context.Context, *pb.RequestDeviceJoinRequest) (*pb.RequestDeviceJoinResponse, error)
	GetDeviceJoinRequest(context.Context, *pb.GetLocalDeviceJoinRequestRequest) (*pb.GetLocalDeviceJoinRequestResponse, error)
	BeginDeviceJoinApproval(context.Context, *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error)
	ConfirmDeviceJoinApproval(context.Context, *pb.ConfirmDeviceJoinApprovalRequest) error
}

type recoveryClient interface {
	SetRecoveryKey(context.Context, *pb.SetRecoveryKeyRequest) error
	PrepareRecoveryAdd(context.Context, *pb.PrepareRecoveryAddRequest) (*pb.PrepareRecoveryAddResponse, error)
	SubmitRecoveryAdd(context.Context, *pb.SubmitRecoveryAddRequest) error
}

type group struct{ newClient cliutil.ClientFactory[Client] }

func New(factory cliutil.ClientFactory[Client]) *cobra.Command {
	g := &group{newClient: factory}
	root := &cobra.Command{Use: "devices", Short: "Manage trusted devices on your verified device roster"}
	list := &cobra.Command{Use: "list", Short: "List roster devices and fingerprints", Args: cobra.NoArgs, RunE: g.list}
	list.Flags().Bool(cliutil.JSONFlagName, false, "Emit JSON instead of a table")
	pending := &cobra.Command{Use: "pending", Short: "List pending device join requests", Args: cobra.NoArgs, RunE: g.pending}
	pending.Flags().Bool(cliutil.JSONFlagName, false, "Emit JSON instead of a table")
	request := &cobra.Command{Use: "request", Short: "Request approval for this daemon with a QR and comparison code", Args: cobra.NoArgs, RunE: g.request}
	request.Flags().String("label", "", "Device label (defaults to this machine's hostname)")
	approve := &cobra.Command{Use: "approve <request>", Short: "Approve a device by scanning its QR or comparing both screens", Args: cobra.ExactArgs(1), RunE: g.approve}
	approve.Flags().String("scan", "", "Scanned approval URL or join payload")
	approve.Flags().Bool("yes", false, "Cannot replace comparing both screens on the code path")
	revoke := &cobra.Command{Use: "revoke <device>", Short: "Revoke a trusted roster device", Args: cobra.ExactArgs(1), RunE: g.revoke}
	revoke.Flags().Bool("yes", false, "Confirm revocation without prompting")
	recovery, recover := g.recoveryCommands()
	root.AddCommand(list, g.fingerprintCommand(), pending, request, approve, revoke, recovery, recover, g.trustResetCommand())
	return root
}
func (g *group) list(cmd *cobra.Command, _ []string) error {
	c, e := g.newClient(cmd)
	if e != nil {
		return e
	}
	v, e := c.ListRosterDevices(cmd.Context())
	if e != nil {
		return formatRosterUpgradeError(cmd, e)
	}
	return writeList(cmd, v)
}
func writeList(cmd *cobra.Command, v *pb.ListRosterDevicesResponse) error {
	var e error
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	if asJSON {
		return printJSON(cmd, v)
	}
	if e = writeResetNotice(cmd, v); e != nil {
		return e
	}
	if _, e = fmt.Fprintf(cmd.OutOrStdout(), "This daemon: %s (%s)\nTo confirm this computer on another device, run %s.\nRecovery key set: %t\n", deviceroster.DisplayText(v.OwnDeviceId), deviceroster.DisplayText(v.MembershipStatus), fingerprintCommandPath, v.HasRecoveryKey); e != nil {
		return e
	}
	if !v.HasRecoveryKey {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "Set up a recovery key with "+recoveryflow.SetupCommand+" before losing access to your devices."); err != nil {
			return err
		}
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, e = fmt.Fprintln(w, "DEVICE ID\tKIND\tLABEL\tFINGERPRINT\tACTIVE\tADDED AT\tREVOKED AT"); e != nil {
		return e
	}
	for _, d := range v.Devices {
		if _, e = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%t\t%s\t%s\n", deviceroster.DisplayText(d.DeviceId), deviceKindLabel(d.Kind), deviceroster.DisplayText(d.Label), deviceroster.DisplayText(d.Fingerprint), d.IsActive, timestamp(d.AddedAt), timestamp(d.RevokedAt)); e != nil {
			return e
		}
	}
	return w.Flush()
}

func deviceKindLabel(kind string) string {
	if kind == string(deviceroster.DeviceKindHostedService) {
		return deviceroster.HostedServiceListLabel
	}
	return deviceroster.DisplayText(kind)
}
func (g *group) pending(cmd *cobra.Command, _ []string) error {
	c, e := g.newClient(cmd)
	if e != nil {
		return e
	}
	v, e := c.ListDeviceJoinRequests(cmd.Context())
	if e != nil {
		return formatRosterUpgradeError(cmd, e)
	}
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	if asJSON {
		return printJSON(cmd, v)
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, e = fmt.Fprintln(w, "REQUEST ID\tSTATE\tEXPIRES AT"); e != nil {
		return e
	}
	for _, j := range v.GetJoinRequests() {
		if _, e = fmt.Fprintf(w, "%s\t%s\t%s\n", deviceroster.DisplayText(j.Id), deviceroster.DisplayText(j.State), timestamp(j.ExpiresAt)); e != nil {
			return e
		}
	}
	return w.Flush()
}
func (g *group) approve(cmd *cobra.Command, args []string) error {
	scanned, e := scanPayload(cmd)
	if e != nil {
		return e
	}
	yes, _ := cmd.Flags().GetBool("yes")
	if scanned == "" && yes {
		return errors.New("--yes cannot replace comparing the code on both screens; use --scan or confirm interactively")
	}
	c, e := g.newClient(cmd)
	if e != nil {
		return e
	}
	if scanned != "" {
		if !yes {
			if p, err := deviceroster.DecodeJoinPayload(scanned); err == nil && p.DeviceKind == deviceroster.DeviceKindHostedService {
				if err := confirmHostedServiceJoin(cmd, p); err != nil {
					return err
				}
			}
		}
	} else {
		if err := confirmJoinApproval(cmd, c, args[0]); err != nil {
			return err
		}
	}
	if e = c.ConfirmDeviceJoinApproval(cmd.Context(), &pb.ConfirmDeviceJoinApprovalRequest{Id: args[0], ScannedPayload: scanned}); e != nil {
		return formatRosterUpgradeError(cmd, e)
	}
	_, e = fmt.Fprintf(cmd.OutOrStdout(), "Approved device request %s\n", deviceroster.DisplayText(args[0]))
	return e
}

func confirmJoinApproval(cmd *cobra.Command, c Client, id string) error {
	hosted, err := isHostedServiceJoin(cmd, c, id)
	if err != nil {
		return err
	}
	if hosted {
		return errors.New("hosted-service join requests require out-of-band verification; rerun with --scan <payload> from the hosted service")
	}
	return confirmComparisonCode(cmd, c, id)
}

func confirmHostedServiceJoin(cmd *cobra.Command, p deviceroster.JoinPayload) error {
	label := deviceroster.DisplayText(p.Label)
	if label == "" {
		label = "Hosted service"
	}
	fp, err := deviceroster.Fingerprint(p.SigningPub, p.SealingPub)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "%s (%s)\nFingerprint: %s\n", label, deviceroster.HostedServiceListLabel, fp); err != nil {
		return err
	}
	return confirm(cmd, "Approve this hosted service to receive plaintext? [y/N] ")
}

func confirmComparisonCode(cmd *cobra.Command, c Client, id string) error {
	if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "Waiting for the browser to respond. Keep its Approve this browser page open…"); err != nil {
		return err
	}
	res, err := c.BeginDeviceJoinApproval(cmd.Context(), &pb.BeginDeviceJoinApprovalRequest{Id: id})
	if err != nil {
		return approvalError(cmd, err)
	}
	if !validCode(res.Code) {
		return errors.New("daemon returned an invalid comparison code")
	}
	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "Comparison code: %s\n", res.Code); err != nil {
		return err
	}
	return confirm(cmd, "Do both screens show this code? [y/N] ")
}

func isHostedServiceJoin(cmd *cobra.Command, c Client, id string) (bool, error) {
	res, err := c.ListDeviceJoinRequests(cmd.Context())
	if err != nil {
		return false, formatRosterUpgradeError(cmd, err)
	}
	for _, req := range res.GetJoinRequests() {
		if req.GetId() != id {
			continue
		}
		p, decErr := deviceroster.DecodeJoinPayload(req.GetRequesterPayload())
		return decErr == nil && p.RequestID == id && p.DeviceKind == deviceroster.DeviceKindHostedService, nil
	}
	return false, nil
}

var errRequesterSilent = errors.New("the browser did not respond within 90 seconds; make sure its Approve this browser page is open, then run boss devices pending and try again with the new request ID")

func approvalError(cmd *cobra.Command, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || rpcerr.KindOf(err) == rpcerr.DeadlineExceeded {
		return errRequesterSilent
	}
	return formatRosterUpgradeError(cmd, err)
}

func formatRosterUpgradeError(cmd *cobra.Command, err error) error {
	return rpcerr.FormatRosterUpgradeErrorForHost(err, hostDestination(cmd))
}

func hostDestination(cmd *cobra.Command) string {
	if cmd == nil || cmd.Root() == nil {
		return ""
	}
	v, _ := cmd.Root().Flags().GetString("host")
	return v
}
func (g *group) revoke(cmd *cobra.Command, args []string) error {
	yes, _ := cmd.Flags().GetBool("yes")
	if !yes {
		if e := confirm(cmd, "Revoke this trusted device? [y/N] "); e != nil {
			return e
		}
	}
	c, e := g.newClient(cmd)
	if e != nil {
		return e
	}
	if e = c.RevokeRosterDevice(cmd.Context(), &pb.RevokeRosterDeviceRequest{DeviceId: args[0]}); e != nil {
		return formatRosterUpgradeError(cmd, e)
	}
	_, e = fmt.Fprintf(cmd.OutOrStdout(), "Revoked device %s\n", deviceroster.DisplayText(args[0]))
	return e
}
func confirm(cmd *cobra.Command, prompt string) error {
	if _, e := fmt.Fprint(cmd.OutOrStdout(), prompt); e != nil {
		return e
	}
	line, e := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if e != nil || !strings.EqualFold(strings.TrimSpace(line), "y") {
		return errors.New("confirmation declined")
	}
	return nil
}
func validCode(v string) bool {
	if len(v) != 6 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func printJSON(cmd *cobra.Command, message proto.Message) error {
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}).Marshal(message)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}
