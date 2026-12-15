package devices

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
	"rsc.io/qr"
)

func (g *group) request(cmd *cobra.Command, _ []string) error {
	c, e := g.newClient(cmd)
	if e != nil {
		return e
	}
	label, _ := cmd.Flags().GetString("label")
	if label == "" {
		label, e = os.Hostname()
		if e != nil {
			return e
		}
	}
	res, e := c.RequestDeviceJoin(cmd.Context(), &pb.RequestDeviceJoinRequest{Label: label})
	if e != nil {
		return formatRosterUpgradeError(cmd, e)
	}
	j := res.GetJoinRequest()
	if j == nil || j.Id == "" || j.RequesterPayload == "" || j.ExpiresAt == nil {
		return errors.New("daemon returned an incomplete join request")
	}
	link, e := approvalURL(j.RequesterPayload)
	if e != nil {
		return e
	}
	if _, e = fmt.Fprintf(cmd.OutOrStdout(), "Request: %s\nExpires: %s\n%s\n", deviceroster.DisplayText(j.Id), timestamp(j.ExpiresAt), link); e != nil {
		return e
	}
	if e = printQR(cmd.OutOrStdout(), link); e != nil {
		return e
	}
	return waitForJoin(cmd, c, j)
}
func waitForJoin(cmd *cobra.Command, c Client, j *pb.LocalDeviceJoinRequest) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastCode := ""
	for {
		if validCode(j.Code) && j.Code != lastCode {
			if _, e := fmt.Fprintf(cmd.OutOrStdout(), "Comparison code: %s\nCompare it with the trusted device before approving.\n", j.Code); e != nil {
				return e
			}
			lastCode = j.Code
		}
		if j.State == "canceled" {
			return errors.New("This request was declined.") //nolint:staticcheck // ST1005: user-facing decline message required by BOS-2957
		}
		if j.State == "expired" || !time.Now().Before(j.ExpiresAt.AsTime()) {
			return errors.New("device join request expired or canceled")
		}
		roster, e := c.ListRosterDevices(cmd.Context())
		if e != nil {
			return formatRosterUpgradeError(cmd, e)
		}
		if roster.GetMembershipStatus() == "member" {
			_, e = fmt.Fprintln(cmd.OutOrStdout(), "This daemon is now a verified roster member")
			return e
		}
		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-ticker.C:
		}
		state, e := c.GetDeviceJoinRequest(cmd.Context(), &pb.GetLocalDeviceJoinRequestRequest{Id: j.Id})
		if e != nil {
			return formatRosterUpgradeError(cmd, e)
		}
		next := state.GetJoinRequest()
		if next == nil || next.Id != j.Id || next.ExpiresAt == nil {
			return errors.New("daemon returned invalid join status")
		}
		j = next
	}
}
func approvalURL(payload string) (string, error) {
	origin := "https://app.bossanova.dev"
	if override := os.Getenv("BOSS_CLOUD_RETURN_URL"); override != "" {
		origin = override
	}
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("BOSS_CLOUD_RETURN_URL must be an absolute HTTP(S) URL")
	}
	u.Path = "/devices/approve"
	u.RawPath = ""
	u.RawQuery = ""
	u.User = nil
	u.Fragment = payload
	u.RawFragment = ""
	return u.String(), nil
}
func scanPayload(cmd *cobra.Command) (string, error) {
	v, _ := cmd.Flags().GetString("scan")
	if strings.TrimSpace(v) == "" {
		return "", nil
	}
	if strings.Contains(v, "://") {
		u, e := url.Parse(v)
		if e != nil || u.Fragment == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return "", errors.New("scanned approval URL must carry a join payload in its fragment")
		}
		return u.Fragment, nil
	}
	return v, nil
}
func timestamp(v *timestamppb.Timestamp) string {
	if v == nil {
		return ""
	}
	return v.AsTime().UTC().Format(time.RFC3339)
}
func printQR(w io.Writer, text string) error {
	c, e := qr.Encode(text, qr.M)
	if e != nil {
		return e
	}
	for y := -4; y < c.Size+4; y += 2 {
		if _, e = fmt.Fprint(w, "\x1b[30;47m"); e != nil {
			return e
		}
		for x := -4; x < c.Size+4; x++ {
			top, bottom := c.Black(x, y), c.Black(x, y+1)
			cell := " "
			if top && bottom {
				cell = "█"
			} else if top {
				cell = "▀"
			} else if bottom {
				cell = "▄"
			}
			if _, e = fmt.Fprint(w, cell); e != nil {
				return e
			}
		}
		if _, e = fmt.Fprintln(w, "\x1b[0m"); e != nil {
			return e
		}
	}
	return nil
}
