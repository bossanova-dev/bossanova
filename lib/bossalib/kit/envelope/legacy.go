package envelope

import (
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// legacyHeaderFields names, per message, the fields that were header fields
// until a release marked them body. A sender from before that release still
// writes them on the header, beside a sealed_body which does not carry them.
var legacyHeaderFields = map[protoreflect.FullName][]protoreflect.Name{
	"bossanova.v1.TrackerIssue": {"title", "branch_name", "url", "state", "existing_branch"},
}

// RestoreLegacyHeaders puts back what an older sender wrote on the header. wire
// is dst as it arrived. Every message in dst that carries none of its legacy
// fields takes them from the same place in wire. A message carrying any of them
// is left alone, so a sealed value is never replaced by a header one.
//
// Open and OpenAs call it. A caller that shows a message it could not open
// calls it on the header it keeps.
func RestoreLegacyHeaders(dst, wire proto.Message) {
	if !isValidMessage(dst) || !isValidMessage(wire) {
		return
	}
	restoreLegacy(dst.ProtoReflect(), wire.ProtoReflect())
}

func restoreLegacy(dst, wire protoreflect.Message) {
	desc := dst.Descriptor()
	if names := legacyHeaderFields[desc.FullName()]; names != nil {
		restoreFields(dst, wire, names)
		return
	}
	if isWellKnownMessage(desc) {
		return
	}
	dst.Range(func(fd protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if fd.Message() == nil || fd.IsMap() || isSealedBodyField(fd) || !wire.Has(fd) {
			return true
		}
		if !fd.IsList() {
			restoreLegacy(value.Message(), wire.Get(fd).Message())
			return true
		}
		list, wireList := value.List(), wire.Get(fd).List()
		for i := range min(list.Len(), wireList.Len()) {
			restoreLegacy(list.Get(i).Message(), wireList.Get(i).Message())
		}
		return true
	})
}

func restoreFields(dst, wire protoreflect.Message, names []protoreflect.Name) {
	fields := dst.Descriptor().Fields()
	if slices.ContainsFunc(names, func(name protoreflect.Name) bool { return dst.Has(fields.ByName(name)) }) {
		return
	}
	for _, name := range names {
		if fd := fields.ByName(name); wire.Has(fd) {
			dst.Set(fd, wire.Get(fd))
		}
	}
}
