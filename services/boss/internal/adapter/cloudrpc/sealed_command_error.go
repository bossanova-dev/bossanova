package cloudrpc

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const notFoundErrorPrefix = "not found: "

func (s *sealedInterceptor) openCommandError(ctx context.Context, err error) error {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		return err
	}
	for _, detail := range connectErr.Details() {
		value, valueErr := detail.Value()
		if valueErr != nil {
			continue
		}
		sealed, ok := value.(*pb.SealedCommandError)
		if !ok || sealed.GetSealedBody() == nil {
			continue
		}
		s.open(ctx, sealed)
		text := formatOpenedCommandErrorText(sealed.GetError(), connectErr.Code())
		if text != "" {
			return replaceConnectErrorMessage(connectErr, text)
		}
	}
	return err
}

func formatOpenedCommandErrorText(text string, code connect.Code) string {
	if code == connect.CodeNotFound {
		return strings.TrimPrefix(text, notFoundErrorPrefix)
	}
	return text
}

func replaceConnectErrorMessage(source *connect.Error, message string) *connect.Error {
	var opened *connect.Error
	if connect.IsWireError(source) {
		opened = connect.NewWireError(source.Code(), errors.New(message))
	} else {
		opened = connect.NewError(source.Code(), errors.New(message))
	}
	for k, vals := range source.Meta() {
		opened.Meta()[k] = slices.Clone(vals)
	}
	for _, detail := range source.Details() {
		opened.AddDetail(detail)
	}
	return opened
}

type rotationPendingError struct{}

func (rotationPendingError) Error() string { return rotationPendingMessage }
