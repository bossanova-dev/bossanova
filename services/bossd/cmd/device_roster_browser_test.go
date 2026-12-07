package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type browserRegistrationClient struct {
	bossanovav1connect.OrchestratorServiceClient
	request *connect.Request[pb.RegisterViewerDeviceRequest]
}

func (c *browserRegistrationClient) RegisterViewerDevice(_ context.Context, request *connect.Request[pb.RegisterViewerDeviceRequest]) (*connect.Response[pb.RegisterViewerDeviceResponse], error) {
	c.request = request
	return connect.NewResponse(&pb.RegisterViewerDeviceResponse{ViewerDevice: &pb.ViewerDevice{Id: "registered-browser", PublicKey: request.Msg.PublicKey, SigningPublicKey: request.Msg.SigningPublicKey}}), nil
}

func TestBrowserRegistrationUsesApproverUserCredential(t *testing.T) {
	client := &browserRegistrationClient{}
	payload := core.JoinPayload{SigningPub: bytes.Repeat([]byte{1}, 32), SealingPub: bytes.Repeat([]byte{2}, 32), Label: "New browser"}
	registration, err := browserRegistration(client, func() string { return "approver-user" })(t.Context(), payload)
	if err != nil || registration.ID != "registered-browser" {
		t.Fatalf("registration: %+v %v", registration, err)
	}
	if client.request.Header().Get("Authorization") != "Bearer approver-user" || !bytes.Equal(client.request.Msg.PublicKey, payload.SealingPub) || !bytes.Equal(client.request.Msg.SigningPublicKey, payload.SigningPub) || client.request.Msg.Label != payload.Label {
		t.Fatal("registration lost approver credentials or signed join keys")
	}
	client.request = nil
	if _, err := browserRegistration(client, func() string { return "" })(t.Context(), payload); err == nil || client.request != nil {
		t.Fatal("missing user token attempted registration")
	}
}

func TestBrowserRegistrationLimitsRegistryLabel(t *testing.T) {
	client := &browserRegistrationClient{}
	payload := core.JoinPayload{Label: strings.Repeat("💻", 80)}
	if _, err := browserRegistration(client, func() string { return "approver" })(t.Context(), payload); err != nil {
		t.Fatal(err)
	}
	if client.request.Msg.Label != strings.Repeat("💻", 64) {
		t.Fatalf("registry label = %q", client.request.Msg.Label)
	}
}
