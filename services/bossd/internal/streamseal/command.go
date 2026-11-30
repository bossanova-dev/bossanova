package streamseal

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	ViewerCommandDomain        = "bossanova viewer command v1\x00"
	ViewerCommandMaxAge        = 5 * time.Minute
	ViewerCommandMaxFutureSkew = 1 * time.Minute
	ViewerCommandNonceSize     = 16
)

const (
	fieldStatementDaemonID       protowire.Number = 1
	fieldStatementViewerDeviceID protowire.Number = 2
	fieldStatementNonce          protowire.Number = 3
	fieldStatementIssuedAt       protowire.Number = 4
	fieldStatementCommand        protowire.Number = 5
)

var (
	ErrViewerSignatureMissing         = errors.New("viewer command signature: missing")
	ErrViewerSignatureInvalid         = errors.New("viewer command signature: invalid")
	ErrViewerSignatureWrongDaemon     = errors.New("viewer command signature: wrong daemon")
	ErrViewerSignatureExpired         = errors.New("viewer command signature: expired or outside clock skew")
	ErrViewerSignatureCommandMismatch = errors.New("viewer command signature: command mismatch")
	ErrViewerSignatureUnknownDevice   = errors.New("viewer command signature: unknown viewer device")
)

type ViewerCommandSignature struct {
	Statement []byte
	Signature []byte
}

type ViewerCommandStatement struct {
	DaemonID       string
	ViewerDeviceID string
	Nonce          []byte
	IssuedAt       time.Time
	Command        proto.Message
}

func ViewerCommandSigningInput(statement []byte) []byte {
	input := make([]byte, 0, len(ViewerCommandDomain)+len(statement))
	input = append(input, ViewerCommandDomain...)
	return append(input, statement...)
}

func PeekViewerDeviceID(statement []byte) (string, error) {
	var deviceID string
	b := statement
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return "", ErrViewerSignatureInvalid
		}
		b = b[n:]
		if num == fieldStatementViewerDeviceID {
			v, m, err := consumeUTF8Field(b, typ)
			if err != nil {
				return "", err
			}
			deviceID = v
			b = b[m:]
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return "", ErrViewerSignatureInvalid
		}
		b = b[m:]
	}
	if deviceID == "" {
		return "", ErrViewerSignatureUnknownDevice
	}
	return deviceID, nil
}

func VerifyViewerCommand(
	sig *ViewerCommandSignature,
	relayed proto.Message,
	ownDaemonID string,
	signingKey ed25519.PublicKey,
	now time.Time,
) (*ViewerCommandStatement, error) {
	if sig == nil || (len(sig.Statement) == 0 && len(sig.Signature) == 0) {
		return nil, ErrViewerSignatureMissing
	}
	if len(sig.Statement) == 0 {
		return nil, ErrViewerSignatureInvalid
	}
	if len(signingKey) != ed25519.PublicKeySize {
		return nil, ErrViewerSignatureUnknownDevice
	}
	if len(sig.Signature) != ed25519.SignatureSize ||
		!ed25519.Verify(signingKey, ViewerCommandSigningInput(sig.Statement), sig.Signature) {
		return nil, ErrViewerSignatureInvalid
	}
	stmt, err := decodeViewerCommandStatement(sig.Statement, relayed)
	if err != nil {
		return nil, err
	}
	if stmt.ViewerDeviceID == "" {
		return nil, ErrViewerSignatureUnknownDevice
	}
	if ownDaemonID == "" || stmt.DaemonID != ownDaemonID {
		return nil, ErrViewerSignatureWrongDaemon
	}
	if stmt.IssuedAt.Before(now.Add(-ViewerCommandMaxAge)) || stmt.IssuedAt.After(now.Add(ViewerCommandMaxFutureSkew)) {
		return nil, ErrViewerSignatureExpired
	}
	if len(stmt.Nonce) != ViewerCommandNonceSize {
		return nil, ErrViewerSignatureInvalid
	}
	if err := verifyViewerCommandArm(stmt.Command, relayed); err != nil {
		return nil, err
	}
	return &stmt, nil
}

func decodeViewerCommandStatement(raw []byte, relayed proto.Message) (ViewerCommandStatement, error) {
	if relayed == nil {
		return ViewerCommandStatement{}, ErrViewerSignatureInvalid
	}
	var (
		stmt     ViewerCommandStatement
		issuedAt *timestamppb.Timestamp
	)
	b := raw
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return ViewerCommandStatement{}, ErrViewerSignatureInvalid
		}
		b = b[n:]
		m, err := decodeStatementField(&stmt, &issuedAt, relayed, num, typ, b)
		if err != nil {
			return ViewerCommandStatement{}, err
		}
		b = b[m:]
	}
	if issuedAt == nil || !issuedAt.IsValid() {
		return ViewerCommandStatement{}, ErrViewerSignatureInvalid
	}
	stmt.IssuedAt = issuedAt.AsTime()
	return stmt, nil
}

func decodeStatementField(
	stmt *ViewerCommandStatement,
	issuedAt **timestamppb.Timestamp,
	relayed proto.Message,
	num protowire.Number,
	typ protowire.Type,
	b []byte,
) (int, error) {
	switch num {
	case fieldStatementDaemonID:
		v, m, err := consumeUTF8Field(b, typ)
		if err != nil {
			return 0, err
		}
		stmt.DaemonID = v
		return m, nil
	case fieldStatementViewerDeviceID:
		v, m, err := consumeUTF8Field(b, typ)
		if err != nil {
			return 0, err
		}
		stmt.ViewerDeviceID = v
		return m, nil
	case fieldStatementNonce:
		v, m, err := consumeBytesField(b, typ)
		if err != nil {
			return 0, err
		}
		stmt.Nonce = bytes.Clone(v)
		return m, nil
	case fieldStatementIssuedAt:
		v, m, err := consumeBytesField(b, typ)
		if err != nil {
			return 0, err
		}
		if *issuedAt == nil {
			*issuedAt = &timestamppb.Timestamp{}
		}
		if err := (proto.UnmarshalOptions{Merge: true}).Unmarshal(v, *issuedAt); err != nil {
			return 0, ErrViewerSignatureInvalid
		}
		return m, nil
	case fieldStatementCommand:
		v, m, err := consumeBytesField(b, typ)
		if err != nil {
			return 0, err
		}
		if stmt.Command == nil {
			stmt.Command = relayed.ProtoReflect().New().Interface()
		}
		if err := (proto.UnmarshalOptions{Merge: true}).Unmarshal(v, stmt.Command); err != nil {
			return 0, ErrViewerSignatureInvalid
		}
		return m, nil
	default:
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return 0, ErrViewerSignatureInvalid
		}
		return m, nil
	}
}

func consumeBytesField(b []byte, typ protowire.Type) ([]byte, int, error) {
	if typ != protowire.BytesType {
		return nil, 0, ErrViewerSignatureInvalid
	}
	v, m := protowire.ConsumeBytes(b)
	if m < 0 {
		return nil, 0, ErrViewerSignatureInvalid
	}
	return v, m, nil
}

func consumeUTF8Field(b []byte, typ protowire.Type) (string, int, error) {
	v, m, err := consumeBytesField(b, typ)
	if err != nil || !utf8.Valid(v) {
		return "", 0, ErrViewerSignatureInvalid
	}
	return string(v), m, nil
}

func verifyViewerCommandArm(signed, relayed proto.Message) error {
	if signed == nil || !relayed.ProtoReflect().IsValid() {
		return ErrViewerSignatureCommandMismatch
	}
	cmdOneof := relayed.ProtoReflect().Descriptor().Oneofs().ByName(protoreflect.Name("cmd"))
	if cmdOneof == nil {
		return ErrViewerSignatureCommandMismatch
	}
	if signed.ProtoReflect().WhichOneof(cmdOneof) == nil || relayed.ProtoReflect().WhichOneof(cmdOneof) == nil {
		return ErrViewerSignatureCommandMismatch
	}
	relayedClone := proto.Clone(relayed)
	cloneReflect := relayedClone.ProtoReflect()
	fields := cloneReflect.Descriptor().Fields()
	if f := fields.ByName(protoreflect.Name("command_id")); f != nil {
		cloneReflect.Clear(f)
	}
	if f := fields.ByName(protoreflect.Name("viewer_signature")); f != nil {
		cloneReflect.Clear(f)
	}
	if !proto.Equal(signed, relayedClone) {
		return ErrViewerSignatureCommandMismatch
	}
	return nil
}
