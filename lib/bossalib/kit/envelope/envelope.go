package envelope

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const aadDomainTag = "bossanova.envelope.aad.v1"

// Message constrains a concrete pointer *T that implements proto.Message.
type Message[T any] interface {
	*T
	proto.Message
}

// Sealer encrypts a plaintext body encoding under a content key and AAD.
type Sealer interface {
	Seal(ref *pb.ContentKeyRef, aad, plain []byte) (*pb.SealedBody, error)
}

// Opener decrypts a SealedBody under the expected AAD.
type Opener interface {
	Open(sealed *pb.SealedBody, aad []byte) ([]byte, error)
}

func isValidMessage(msg proto.Message) bool {
	return msg != nil && msg.ProtoReflect().IsValid()
}

// Split clones msg, moves every SEAL_PART_BODY (and unmarked) field into a
// deterministic protobuf encoding, clears those fields (and any nested
// sealed_body) on the cloned header, and leaves the root sealed_body untouched
// on the header.
func Split[T any, M Message[T]](msg M) (*T, []byte, error) {
	if !isValidMessage(msg) {
		return nil, nil, errors.New("envelope: message is nil")
	}
	header := proto.CloneOf(msg)
	bodyMsg := msg.ProtoReflect().New()
	splitMessage(header.ProtoReflect(), bodyMsg, true)

	bodyBytes, err := (proto.MarshalOptions{Deterministic: true}).Marshal(bodyMsg.Interface())
	if err != nil {
		return nil, nil, fmt.Errorf("envelope: marshal body: %w", err)
	}
	return (*T)(header), bodyBytes, nil
}

// HasBody reports whether msg carries a body (or unmarked) field, including
// one nested in a header-marked submessage. sealed_body is not a body field.
func HasBody(msg proto.Message) bool {
	if !isValidMessage(msg) {
		return false
	}
	body := msg.ProtoReflect().New()
	splitMessage(proto.Clone(msg).ProtoReflect(), body, true)
	return hasAnyField(body)
}

// Header returns a clone of msg with all SEAL_PART_BODY (and unmarked) fields
// cleared, including inside header-marked submessages, while keeping
// sealed_body and all other header fields intact. Returns nil if msg is nil.
func Header[T any, M Message[T]](msg M) *T {
	if !isValidMessage(msg) {
		return nil
	}
	header := proto.CloneOf(msg)
	clearBodyFields(header.ProtoReflect(), true)
	return (*T)(header)
}

// Merge unmarshals body produced by Split and restores every SEAL_PART_BODY
// (and unmarked) field into msg in place. Header-marked scalar/leaf fields
// carried in body are ignored so a tampered body cannot overwrite plaintext
// header fields.
func Merge(msg proto.Message, body []byte) error {
	if !isValidMessage(msg) {
		return errors.New("envelope: message is nil")
	}
	if len(body) == 0 {
		return nil
	}
	bodyMsg := msg.ProtoReflect().New()
	if err := proto.Unmarshal(body, bodyMsg.Interface()); err != nil {
		return fmt.Errorf("envelope: unmarshal body: %w", err)
	}
	return mergeMessage(msg.ProtoReflect(), bodyMsg)
}

// HeaderAAD builds canonical deterministic associated data binding msg's proto
// full name and the values of the named identity header fields. Each name may
// be a top-level field or a dot-separated path through singular SEAL_PART_HEADER
// submessages (for example "chat.id" on ChatDelta). Every segment must exist,
// must not be sealed_body, and must be marked SEAL_PART_HEADER. Non-identity
// header fields and body fields do not affect the output.
func HeaderAAD(msg proto.Message, identityFields []string) ([]byte, error) {
	if !isValidMessage(msg) {
		return nil, errors.New("envelope: message is nil")
	}
	md := msg.ProtoReflect().Descriptor()
	sortedNames := slices.Clone(identityFields)
	slices.Sort(sortedNames)

	aadMsg := msg.ProtoReflect().New()
	for i, name := range sortedNames {
		if name == "" {
			return nil, errors.New("envelope: empty identity field name")
		}
		if i > 0 && name == sortedNames[i-1] {
			return nil, fmt.Errorf("envelope: duplicate identity field %q on %s", name, md.FullName())
		}
		path, err := resolveIdentityPath(md, name)
		if err != nil {
			return nil, err
		}
		copyIdentityPath(aadMsg, msg.ProtoReflect(), path)
	}
	clearBodyFields(aadMsg, false)

	valueBytes, err := (proto.MarshalOptions{Deterministic: true}).Marshal(aadMsg.Interface())
	if err != nil {
		return nil, fmt.Errorf("envelope: marshal AAD fields: %w", err)
	}

	var buf []byte
	buf = appendLenPrefixed(buf, []byte(aadDomainTag))
	buf = appendLenPrefixed(buf, []byte(md.FullName()))
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(sortedNames)))
	for _, name := range sortedNames {
		buf = appendLenPrefixed(buf, []byte(name))
	}
	buf = appendLenPrefixed(buf, valueBytes)
	return buf, nil
}

func resolveIdentityPath(md protoreflect.MessageDescriptor, path string) ([]protoreflect.FieldDescriptor, error) {
	segments := strings.Split(path, ".")
	fds := make([]protoreflect.FieldDescriptor, 0, len(segments))
	cur := md
	for i, seg := range segments {
		if seg == "" {
			return nil, fmt.Errorf("envelope: invalid identity field path %q on %s", path, md.FullName())
		}
		fd := cur.Fields().ByName(protoreflect.Name(seg))
		if fd == nil {
			return nil, fmt.Errorf("envelope: unknown identity field %q on %s", path, md.FullName())
		}
		if isSealedBodyField(fd) {
			return nil, fmt.Errorf("envelope: identity field %s.%s cannot bind sealed_body", md.FullName(), path)
		}
		if PartOf(fd) != pb.SealPart_SEAL_PART_HEADER {
			return nil, fmt.Errorf("envelope: identity field %s.%s is not marked SEAL_PART_HEADER", md.FullName(), path)
		}
		if i < len(segments)-1 {
			if fd.IsList() || fd.IsMap() || fd.Kind() != protoreflect.MessageKind {
				return nil, fmt.Errorf("envelope: identity field %s.%s cannot traverse non-singular-message segment %q", md.FullName(), path, seg)
			}
			cur = fd.Message()
		}
		fds = append(fds, fd)
	}
	return fds, nil
}

func copyIdentityPath(dst, src protoreflect.Message, path []protoreflect.FieldDescriptor) {
	leafIdx := len(path) - 1
	for _, fd := range path[:leafIdx] {
		if !src.Has(fd) {
			return
		}
		src = src.Get(fd).Message()
	}
	leaf := path[leafIdx]
	if !src.Has(leaf) {
		return
	}
	for _, fd := range path[:leafIdx] {
		dst = dst.Mutable(fd).Message()
	}
	copyField(dst, src, leaf)
}

// Seal splits msg, computes HeaderAAD over identityFields, encrypts the body
// with sealer under ref, and returns the header clone carrying sealed_body.
func Seal[T any, M Message[T]](msg M, ref *pb.ContentKeyRef, identityFields []string, sealer Sealer) (*T, error) {
	if !isValidMessage(msg) {
		return nil, errors.New("envelope: message is nil")
	}
	if ref == nil {
		return nil, errors.New("envelope: content key ref is nil")
	}
	if sealer == nil {
		return nil, errors.New("envelope: sealer is nil")
	}
	md := msg.ProtoReflect().Descriptor()
	if !IsSealedRoot(md) {
		return nil, fmt.Errorf("envelope: %s is not a sealed root", md.FullName())
	}

	header, bodyBytes, err := Split(msg)
	if err != nil {
		return nil, err
	}
	headerMsg := M(header)
	aad, err := HeaderAAD(headerMsg, identityFields)
	if err != nil {
		return nil, err
	}
	sealed, err := sealer.Seal(ref, aad, bodyBytes)
	if err != nil {
		return nil, fmt.Errorf("envelope: seal body: %w", err)
	}
	if sealed == nil {
		return nil, errors.New("envelope: sealer returned nil SealedBody")
	}
	sealed = proto.CloneOf(sealed)
	sealed.SealedType = string(md.FullName())
	if err := setSealedBody(headerMsg.ProtoReflect(), sealed); err != nil {
		return nil, err
	}
	return header, nil
}

// Open clones msg, verifies and opens its sealed_body using opener and
// HeaderAAD over identityFields, merges the decrypted body back in, and clears
// sealed_body on the returned clone. If msg carries no sealed_body, Open
// returns an unchanged clone.
func Open[T any, M Message[T]](msg M, identityFields []string, opener Opener) (*T, error) {
	if !isValidMessage(msg) {
		return nil, errors.New("envelope: message is nil")
	}
	if opener == nil {
		return nil, errors.New("envelope: opener is nil")
	}
	md := msg.ProtoReflect().Descriptor()
	if !IsSealedRoot(md) {
		return nil, fmt.Errorf("envelope: %s is not a sealed root", md.FullName())
	}

	opened := proto.CloneOf(msg)
	openedReflect := opened.ProtoReflect()
	fd := md.Fields().ByName(protoreflect.Name(SealedBodyFieldName))
	if !openedReflect.Has(fd) {
		return (*T)(opened), nil
	}

	sealed, err := getSealedBody(openedReflect, fd)
	if err != nil {
		return nil, err
	}
	if err := checkSealedType(sealed, md.FullName()); err != nil {
		return nil, err
	}
	aad, err := HeaderAAD(opened, identityFields)
	if err != nil {
		return nil, err
	}
	plain, err := opener.Open(sealed, aad)
	if err != nil {
		return nil, fmt.Errorf("envelope: open body: %w", err)
	}
	clearBodyFields(openedReflect, false)
	if err := Merge(opened, plain); err != nil {
		return nil, err
	}
	openedReflect.Clear(fd)
	RestoreLegacyHeaders(opened, msg)
	return (*T)(opened), nil
}

// OpenAs opens dst's sealed_body as a body sealed over sealedAs, a different
// message type, and copies its body fields into dst by name (MergeByName).
// The AAD is rebuilt from a sealedAs header holding dst's same-named
// identity fields, so it matches what the sender bound over its own message.
// dst is changed in place: its wire body fields are cleared before the merge
// and its sealed_body after it, so pass a clone when an error must leave the
// original untouched.
func OpenAs(dst proto.Message, sealedAs protoreflect.MessageType, identityFields []string, opener Opener) error {
	if !isValidMessage(dst) || sealedAs == nil {
		return errors.New("envelope: message is nil")
	}
	if opener == nil {
		return errors.New("envelope: opener is nil")
	}
	m := dst.ProtoReflect()
	if !IsSealedRoot(m.Descriptor()) {
		return fmt.Errorf("envelope: %s is not a sealed root", m.Descriptor().FullName())
	}
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(SealedBodyFieldName))
	if !m.Has(fd) {
		return fmt.Errorf("envelope: %s carries no sealed_body", m.Descriptor().FullName())
	}
	sealed, err := getSealedBody(m, fd)
	if err != nil {
		return err
	}
	want := sealedAs.Descriptor().FullName()
	if sealed.GetSealedType() != string(want) {
		return fmt.Errorf("envelope: body sealed as %q, not %s", sealed.GetSealedType(), want)
	}
	header := sealedAs.New()
	for _, name := range identityFields {
		if err := copyIdentityByName(header, m, protoreflect.Name(name)); err != nil {
			return err
		}
	}
	aad, err := HeaderAAD(header.Interface(), identityFields)
	if err != nil {
		return err
	}
	plain, err := opener.Open(sealed, aad)
	if err != nil {
		return fmt.Errorf("envelope: open body: %w", err)
	}
	body := sealedAs.New()
	if err := proto.Unmarshal(plain, body.Interface()); err != nil {
		return fmt.Errorf("envelope: unmarshal body: %w", err)
	}
	wire := proto.Clone(dst)
	clearBodyFields(m, true)
	if err := MergeByName(dst, body.Interface()); err != nil {
		return err
	}
	m.Clear(fd)
	RestoreLegacyHeaders(dst, wire)
	return nil
}

func copyIdentityByName(dst, src protoreflect.Message, name protoreflect.Name) error {
	dfd := dst.Descriptor().Fields().ByName(name)
	sfd := src.Descriptor().Fields().ByName(name)
	if dfd == nil || sfd == nil || !sameShape(dfd, sfd) || PartOf(sfd) != pb.SealPart_SEAL_PART_HEADER {
		return fmt.Errorf("envelope: identity field %q differs between %s and %s", name, dst.Descriptor().FullName(), src.Descriptor().FullName())
	}
	if src.Has(sfd) {
		copyByName(dst, src, dfd, sfd)
	}
	return nil
}

// MergeByName copies src's body fields into dst's same-named body fields, and
// descends into same-named header submessages of the same type to restore the
// body fields nested there. src is a body decoded as one message type (a proxy
// request), dst the message a receiver acts on (its command arm). A body field
// dst lacks, marks as header or declares with another shape is an error, so a
// sealed body can neither write a plaintext header field nor be dropped
// silently. Header scalars in src are ignored.
func MergeByName(dst, src proto.Message) error {
	if !isValidMessage(dst) || !isValidMessage(src) {
		return errors.New("envelope: message is nil")
	}
	return mergeByName(dst.ProtoReflect(), src.ProtoReflect())
}

func mergeByName(dst, src protoreflect.Message) error {
	var mergeErr error
	src.Range(func(sfd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		mergeErr = mergeFieldByName(dst, src, sfd)
		return mergeErr == nil
	})
	return mergeErr
}

func mergeFieldByName(dst, src protoreflect.Message, sfd protoreflect.FieldDescriptor) error {
	if isSealedBodyField(sfd) {
		return nil
	}
	body := PartOf(sfd) == pb.SealPart_SEAL_PART_BODY
	if !body && (sfd.Kind() != protoreflect.MessageKind || sfd.IsMap()) {
		return nil
	}
	dfd := dst.Descriptor().Fields().ByName(sfd.Name())
	if dfd == nil || !sameShape(dfd, sfd) || (PartOf(dfd) == pb.SealPart_SEAL_PART_BODY) != body {
		return fmt.Errorf("envelope: %s.%s has no matching field on %s", src.Descriptor().FullName(), sfd.Name(), dst.Descriptor().FullName())
	}
	if body {
		if !canWriteBodyField(dst, dfd) {
			return fmt.Errorf("envelope: %s conflicts with a header oneof member", dfd.FullName())
		}
		copyByName(dst, src, dfd, sfd)
		return nil
	}
	if sfd.IsList() {
		srcList, dstList := src.Get(sfd).List(), dst.Mutable(dfd).List()
		if srcList.Len() != dstList.Len() {
			return fmt.Errorf("envelope: field %s repeated length mismatch", dfd.FullName())
		}
		for i := 0; i < srcList.Len(); i++ {
			if err := mergeMessage(dstList.Get(i).Message(), srcList.Get(i).Message()); err != nil {
				return err
			}
		}
		return nil
	}
	if !dst.Has(dfd) {
		return fmt.Errorf("envelope: field %s missing from header", dfd.FullName())
	}
	return mergeMessage(dst.Mutable(dfd).Message(), src.Get(sfd).Message())
}

func sameShape(a, b protoreflect.FieldDescriptor) bool {
	if a.Kind() != b.Kind() || a.IsList() != b.IsList() || a.IsMap() != b.IsMap() {
		return false
	}
	if a.IsMap() {
		return sameShape(a.MapKey(), b.MapKey()) && sameShape(a.MapValue(), b.MapValue())
	}
	switch a.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return a.Message().FullName() == b.Message().FullName()
	case protoreflect.EnumKind:
		return a.Enum().FullName() == b.Enum().FullName()
	default:
		return true
	}
}

func copyByName(dst, src protoreflect.Message, dfd, sfd protoreflect.FieldDescriptor) {
	switch {
	case sfd.IsList():
		srcList, dstList := src.Get(sfd).List(), dst.NewField(dfd).List()
		for i := 0; i < srcList.Len(); i++ {
			dstList.Append(cloneValue(dstList.NewElement, sfd, srcList.Get(i)))
		}
		dst.Set(dfd, protoreflect.ValueOfList(dstList))
	case sfd.IsMap():
		dstMap := dst.NewField(dfd).Map()
		src.Get(sfd).Map().Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
			dstMap.Set(k, cloneValue(dstMap.NewValue, sfd.MapValue(), v))
			return true
		})
		dst.Set(dfd, protoreflect.ValueOfMap(dstMap))
	default:
		dst.Set(dfd, cloneValue(func() protoreflect.Value { return dst.NewField(dfd) }, sfd, src.Get(sfd)))
	}
}

func checkSealedType(sealed *pb.SealedBody, want protoreflect.FullName) error {
	if got := sealed.GetSealedType(); got != "" && got != string(want) {
		return fmt.Errorf("envelope: body sealed as %s, not %s", got, want)
	}
	return nil
}

func splitMessage(header, body protoreflect.Message, keepRootSealedBody bool) {
	if unknown := header.GetUnknown(); len(unknown) > 0 {
		body.SetUnknown(bytes.Clone(unknown))
		header.SetUnknown(nil)
	}
	if isWellKnownMessage(header.Descriptor()) {
		return
	}
	fields := header.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if !header.Has(fd) {
			continue
		}
		if isSealedBodyField(fd) {
			if !keepRootSealedBody {
				header.Clear(fd)
			}
			continue
		}
		if PartOf(fd) == pb.SealPart_SEAL_PART_BODY {
			copyField(body, header, fd)
			header.Clear(fd)
			continue
		}
		splitHeaderField(header, body, fd)
	}
}

func splitHeaderField(header, body protoreflect.Message, fd protoreflect.FieldDescriptor) {
	if fd.IsMap() {
		if val := fd.MapValue(); val.Kind() == protoreflect.MessageKind {
			splitHeaderMap(header, body, fd)
		}
		return
	}
	if fd.Kind() != protoreflect.MessageKind {
		return
	}
	if fd.IsList() {
		splitHeaderList(header, body, fd)
		return
	}
	bodyChild := body.NewField(fd).Message()
	splitMessage(header.Mutable(fd).Message(), bodyChild, false)
	if hasAnyField(bodyChild) {
		body.Set(fd, protoreflect.ValueOfMessage(bodyChild))
	}
}

func splitHeaderList(header, body protoreflect.Message, fd protoreflect.FieldDescriptor) {
	hdrList := header.Mutable(fd).List()
	tmpList := body.NewField(fd).List()
	anyBody := false
	for i := 0; i < hdrList.Len(); i++ {
		elem := tmpList.NewElement()
		splitMessage(hdrList.Get(i).Message(), elem.Message(), false)
		if hasAnyField(elem.Message()) {
			anyBody = true
		}
		tmpList.Append(elem)
	}
	if anyBody {
		body.Set(fd, protoreflect.ValueOfList(tmpList))
	}
}

func splitHeaderMap(header, body protoreflect.Message, fd protoreflect.FieldDescriptor) {
	hdrMap := header.Mutable(fd).Map()
	keys := make([]protoreflect.MapKey, 0, hdrMap.Len())
	hdrMap.Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
		keys = append(keys, k)
		return true
	})
	tmpMap := body.NewField(fd).Map()
	anyBody := false
	for _, k := range keys {
		val := tmpMap.NewValue()
		splitMessage(hdrMap.Get(k).Message(), val.Message(), false)
		if hasAnyField(val.Message()) {
			tmpMap.Set(k, val)
			anyBody = true
		}
	}
	if anyBody {
		body.Set(fd, protoreflect.ValueOfMap(tmpMap))
	}
}

func clearBodyFields(m protoreflect.Message, keepRootSealedBody bool) {
	if len(m.GetUnknown()) > 0 {
		m.SetUnknown(nil)
	}
	if isWellKnownMessage(m.Descriptor()) {
		return
	}
	fields := m.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if !m.Has(fd) {
			continue
		}
		if isSealedBodyField(fd) {
			if !keepRootSealedBody {
				m.Clear(fd)
			}
			continue
		}
		if PartOf(fd) == pb.SealPart_SEAL_PART_BODY {
			m.Clear(fd)
			continue
		}
		clearHeaderField(m, fd)
	}
}

func clearHeaderField(m protoreflect.Message, fd protoreflect.FieldDescriptor) {
	if fd.IsMap() {
		if val := fd.MapValue(); val.Kind() == protoreflect.MessageKind {
			m.Mutable(fd).Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool {
				clearBodyFields(v.Message(), false)
				return true
			})
		}
		return
	}
	if fd.Kind() != protoreflect.MessageKind {
		return
	}
	if fd.IsList() {
		list := m.Mutable(fd).List()
		for i := 0; i < list.Len(); i++ {
			clearBodyFields(list.Get(i).Message(), false)
		}
		return
	}
	clearBodyFields(m.Mutable(fd).Message(), false)
}

func mergeMessage(dst, src protoreflect.Message) error {
	if unknown := src.GetUnknown(); len(unknown) > 0 {
		dst.SetUnknown(bytes.Clone(unknown))
	}
	if isWellKnownMessage(src.Descriptor()) {
		return nil
	}
	fields := src.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if !src.Has(fd) || isSealedBodyField(fd) {
			continue
		}
		if PartOf(fd) == pb.SealPart_SEAL_PART_BODY {
			if canWriteBodyField(dst, fd) {
				copyField(dst, src, fd)
			}
			continue
		}
		if err := mergeHeaderField(dst, src, fd); err != nil {
			return err
		}
	}
	return nil
}

func canWriteBodyField(dst protoreflect.Message, fd protoreflect.FieldDescriptor) bool {
	oneof := fd.ContainingOneof()
	if oneof == nil || oneof.IsSynthetic() {
		return true
	}
	existing := dst.WhichOneof(oneof)
	return existing == nil || PartOf(existing) != pb.SealPart_SEAL_PART_HEADER
}

func mergeHeaderField(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor) error {
	if fd.IsMap() {
		if val := fd.MapValue(); val.Kind() == protoreflect.MessageKind {
			return mergeHeaderMap(dst, src, fd)
		}
		return nil
	}
	if fd.Kind() != protoreflect.MessageKind {
		return nil
	}
	if fd.IsList() {
		return mergeHeaderList(dst, src, fd)
	}
	if !dst.Has(fd) {
		return fmt.Errorf("envelope: field %s missing from header", fd.FullName())
	}
	return mergeMessage(dst.Mutable(fd).Message(), src.Get(fd).Message())
}

func mergeHeaderList(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor) error {
	srcList := src.Get(fd).List()
	if srcList.Len() == 0 {
		return nil
	}
	dstList := dst.Mutable(fd).List()
	if dstList.Len() != srcList.Len() {
		return fmt.Errorf(
			"envelope: field %s repeated length mismatch: header has %d, body has %d",
			fd.FullName(), dstList.Len(), srcList.Len(),
		)
	}
	for i := 0; i < srcList.Len(); i++ {
		if err := mergeMessage(dstList.Get(i).Message(), srcList.Get(i).Message()); err != nil {
			return err
		}
	}
	return nil
}

func mergeHeaderMap(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor) error {
	srcMap := src.Get(fd).Map()
	if srcMap.Len() == 0 {
		return nil
	}
	dstMap := dst.Mutable(fd).Map()
	var mergeErr error
	srcMap.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
		if !dstMap.Has(k) {
			mergeErr = fmt.Errorf("envelope: field %s map key %v missing from header", fd.FullName(), k.Interface())
			return false
		}
		if err := mergeMessage(dstMap.Get(k).Message(), v.Message()); err != nil {
			mergeErr = err
			return false
		}
		return true
	})
	return mergeErr
}

func copyField(dst, src protoreflect.Message, fd protoreflect.FieldDescriptor) {
	if fd.IsList() {
		srcList := src.Get(fd).List()
		dstList := dst.NewField(fd).List()
		for i := 0; i < srcList.Len(); i++ {
			dstList.Append(cloneValue(dstList.NewElement, fd, srcList.Get(i)))
		}
		dst.Set(fd, protoreflect.ValueOfList(dstList))
		return
	}
	if fd.IsMap() {
		srcMap := src.Get(fd).Map()
		dstMap := dst.NewField(fd).Map()
		valDesc := fd.MapValue()
		srcMap.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
			dstMap.Set(k, cloneValue(dstMap.NewValue, valDesc, v))
			return true
		})
		dst.Set(fd, protoreflect.ValueOfMap(dstMap))
		return
	}
	dst.Set(fd, cloneValue(func() protoreflect.Value { return dst.NewField(fd) }, fd, src.Get(fd)))
}

func cloneValue(newVal func() protoreflect.Value, fd protoreflect.FieldDescriptor, v protoreflect.Value) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes(bytes.Clone(v.Bytes()))
	case protoreflect.MessageKind, protoreflect.GroupKind:
		dstMsg := newVal().Message()
		proto.Merge(dstMsg.Interface(), v.Message().Interface())
		return protoreflect.ValueOfMessage(dstMsg)
	default:
		return v
	}
}

func hasAnyField(m protoreflect.Message) bool {
	if len(m.GetUnknown()) > 0 {
		return true
	}
	found := false
	m.Range(func(protoreflect.FieldDescriptor, protoreflect.Value) bool {
		found = true
		return false
	})
	return found
}

func appendLenPrefixed(dst, data []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(data)))
	return append(dst, data...)
}

func setSealedBody(m protoreflect.Message, sealed *pb.SealedBody) error {
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(SealedBodyFieldName))
	dst := m.NewField(fd).Message()
	if dst.Descriptor() == sealed.ProtoReflect().Descriptor() {
		proto.Merge(dst.Interface(), sealed)
		m.Set(fd, protoreflect.ValueOfMessage(dst))
		return nil
	}
	raw, err := proto.Marshal(sealed)
	if err != nil {
		return fmt.Errorf("envelope: marshal sealed_body: %w", err)
	}
	if err := proto.Unmarshal(raw, dst.Interface()); err != nil {
		return fmt.Errorf("envelope: unmarshal sealed_body: %w", err)
	}
	m.Set(fd, protoreflect.ValueOfMessage(dst))
	return nil
}

func getSealedBody(m protoreflect.Message, fd protoreflect.FieldDescriptor) (*pb.SealedBody, error) {
	val := m.Get(fd).Message()
	if sb, ok := val.Interface().(*pb.SealedBody); ok {
		return proto.CloneOf(sb), nil
	}
	raw, err := proto.Marshal(val.Interface())
	if err != nil {
		return nil, fmt.Errorf("envelope: marshal sealed_body: %w", err)
	}
	out := &pb.SealedBody{}
	if err := proto.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("envelope: unmarshal sealed_body: %w", err)
	}
	return out, nil
}
