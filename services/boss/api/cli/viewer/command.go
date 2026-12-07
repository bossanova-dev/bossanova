// Package viewer preserves local viewer inspection and legacy revocation.
package viewer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/recurser/boss/api/cli/cliutil"
	"github.com/recurser/boss/api/cli/devices"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

// Client reads local viewer pins and the verified device roster.
type Client interface {
	devices.ListClient
	GetViewerDeviceStatus(context.Context) (*pb.GetViewerDeviceStatusResponse, error)
	ListViewerDevices(context.Context) (*pb.ListLocalViewerDevicesResponse, error)
	RevokeViewerDevice(context.Context, *pb.RevokeViewerDeviceRequest) error
}

type group struct{ newClient cliutil.ClientFactory[Client] }

// New preserves local inspection and revocation while new approvals use the roster.
func New(factory cliutil.ClientFactory[Client]) *cobra.Command {
	g := group{newClient: factory}
	root := devices.Deprecated("viewer", "boss viewer", func(cmd *cobra.Command) (devices.ListClient, error) { return factory(cmd) })
	for _, cmd := range root.Commands() {
		switch cmd.Name() {
		case "status":
			cmd.RunE = g.status
		case "list", "ls":
			cmd.Flags().Lookup(cliutil.JSONFlagName).Usage = "Emit a stable JSON schema instead of a table"
			cmd.RunE = g.list
		case "revoke":
			cmd.Use = "revoke <viewer-id>"
			cmd.Args = cobra.ExactArgs(1)
			cmd.RunE = g.revoke
		}
	}
	return root
}

func (g group) status(cmd *cobra.Command, _ []string) error {
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	status, err := client.GetViewerDeviceStatus(cmd.Context())
	if err != nil {
		return err
	}
	asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName)
	if asJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(status)
	}
	if !status.GetIsAvailable() {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "Daemon fingerprint unavailable")
	} else {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Daemon fingerprint: %s\n", tableText(status.GetDaemonFingerprint()))
	}
	return err
}

func (g group) list(cmd *cobra.Command, _ []string) error {
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	response, err := client.ListViewerDevices(cmd.Context())
	if err != nil {
		return err
	}
	pins := pinRows(response.GetDevices())
	if asJSON, _ := cmd.Flags().GetBool(cliutil.JSONFlagName); asJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(pins)
	}
	return writePinTable(cmd, pins)
}

// pinJSON is the stable `boss viewer list --json` schema: every field is always present.
type pinJSON struct {
	ViewerDeviceID string `json:"viewer_device_id"`
	Label          string `json:"label"`
	Fingerprint    string `json:"fingerprint"`
	HasSigningKey  bool   `json:"has_signing_key"`
	IsApproved     bool   `json:"is_approved"`
	ApprovedAt     string `json:"approved_at"`
}

func pinRows(devices []*pb.LocalViewerDevice) []pinJSON {
	rows := make([]pinJSON, 0, len(devices))
	for _, d := range devices {
		row := pinJSON{ViewerDeviceID: d.GetViewerDeviceId(), Label: d.GetLabel(), Fingerprint: d.GetFingerprint(), HasSigningKey: d.GetHasSigningKey(), IsApproved: d.GetIsApproved()}
		if approvedAt := d.GetApprovedAt(); approvedAt != nil {
			row.ApprovedAt = approvedAt.AsTime().UTC().Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	return rows
}

func writePinTable(cmd *cobra.Command, pins []pinJSON) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "VIEWER DEVICE ID\tLABEL\tFINGERPRINT\tSIGNING\tAPPROVED\tAPPROVED AT"); err != nil {
		return err
	}
	for _, p := range pins {
		signing := "no"
		if p.HasSigningKey {
			signing = "yes"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%t\t%s\n", tableText(p.ViewerDeviceID), tableText(p.Label), tableText(p.Fingerprint), signing, p.IsApproved, p.ApprovedAt); err != nil {
			return err
		}
	}
	return w.Flush()
}

func tableText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, value)
}

func (g group) revoke(cmd *cobra.Command, args []string) error {
	client, err := g.newClient(cmd)
	if err != nil {
		return err
	}
	return client.RevokeViewerDevice(cmd.Context(), &pb.RevokeViewerDeviceRequest{ViewerDeviceId: args[0]})
}
