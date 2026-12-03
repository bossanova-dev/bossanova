package main

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/daemontest"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type devicesWiringDaemon struct {
	bossanovav1connect.UnimplementedDaemonServiceHandler
	listCalls int
}

func (d *devicesWiringDaemon) ListRosterDevices(context.Context, *connect.Request[pb.ListRosterDevicesRequest]) (*connect.Response[pb.ListRosterDevicesResponse], error) {
	d.listCalls++
	return connect.NewResponse(&pb.ListRosterDevicesResponse{OwnDeviceId: "own-device", MembershipStatus: "member", Devices: []*pb.RosterDevice{{DeviceId: "own-device", Fingerprint: "ABCD-EFGH-IJKL-MNOP", IsActive: true}}}), nil
}
func TestDevicesLocalWiring_DeviceRoster_AC284904(t *testing.T) {
	daemon := &devicesWiringDaemon{}
	socket := daemontest.Serve(t, daemon)
	out, status := executeBoss(t, socket, "devices", "list")
	if status != 0 || !strings.Contains(out, "ABCD-EFGH-IJKL-MNOP") || daemon.listCalls != 1 {
		t.Fatalf("local out=%q status=%d calls=%d", out, status, daemon.listCalls)
	}
	out, status = executeBoss(t, socket, "--remote", "https://example.invalid", "devices", "list")
	if status == 0 || out != "" || daemon.listCalls != 1 {
		t.Fatalf("remote out=%q status=%d calls=%d", out, status, daemon.listCalls)
	}
}
