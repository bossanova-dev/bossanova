package main

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
)

func browserRegistration(client bossanovav1connect.OrchestratorServiceClient, userToken func() string) func(context.Context, core.JoinPayload) (deviceroster.BrowserRegistration, error) {
	return func(ctx context.Context, payload core.JoinPayload) (deviceroster.BrowserRegistration, error) {
		if client == nil || userToken == nil {
			return deviceroster.BrowserRegistration{}, errors.New("browser registration requires a signed-in trusted approver")
		}
		userJWT := userToken()
		if userJWT == "" {
			return deviceroster.BrowserRegistration{}, errors.New("browser registration requires a signed-in trusted approver")
		}
		request := connect.NewRequest(&pb.RegisterViewerDeviceRequest{PublicKey: payload.SealingPub, SigningPublicKey: payload.SigningPub, Label: string([]rune(payload.Label)[:min(len([]rune(payload.Label)), 64)])})
		request.Header().Set("Authorization", "Bearer "+userJWT)
		response, err := client.RegisterViewerDevice(ctx, request)
		if err != nil {
			return deviceroster.BrowserRegistration{}, err
		}
		device := response.Msg.GetViewerDevice()
		return deviceroster.BrowserRegistration{ID: device.GetId(), SigningPub: device.GetSigningPublicKey(), SealingPub: device.GetPublicKey()}, nil
	}
}
