package envelope

import (
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// SealedBodyFieldName is the proto field name that identifies a sealed root
// message when typed as bossanova.v1.SealedBody.
const SealedBodyFieldName = "sealed_body"

var sealedBodyFullName = (*pb.SealedBody)(nil).ProtoReflect().Descriptor().FullName()

// IsSealedRoot reports whether desc declares a singular field named
// sealed_body of type bossanova.v1.SealedBody.
func IsSealedRoot(desc protoreflect.MessageDescriptor) bool {
	if desc == nil || desc.IsMapEntry() {
		return false
	}
	return isSealedBodyField(desc.Fields().ByName(protoreflect.Name(SealedBodyFieldName)))
}

func isSealedBodyField(fd protoreflect.FieldDescriptor) bool {
	if fd == nil || fd.IsList() || fd.IsMap() {
		return false
	}
	if fd.Name() != protoreflect.Name(SealedBodyFieldName) {
		return false
	}
	if fd.Kind() != protoreflect.MessageKind {
		return false
	}
	return fd.Message().FullName() == sealedBodyFullName
}

func rawMark(field protoreflect.FieldDescriptor) (pb.SealPart, bool) {
	if field == nil {
		return pb.SealPart_SEAL_PART_UNSPECIFIED, false
	}
	opts := field.Options()
	if opts == nil || !proto.HasExtension(opts, pb.E_Seal) {
		return pb.SealPart_SEAL_PART_UNSPECIFIED, false
	}
	part, ok := proto.GetExtension(opts, pb.E_Seal).(pb.SealPart)
	if !ok {
		return pb.SealPart_SEAL_PART_UNSPECIFIED, false
	}
	switch part {
	case pb.SealPart_SEAL_PART_HEADER, pb.SealPart_SEAL_PART_BODY:
		return part, true
	default:
		return pb.SealPart_SEAL_PART_UNSPECIFIED, false
	}
}

// HasExplicitMark reports whether field carries an explicit (bossanova.v1.seal)
// option set to SEAL_PART_HEADER or SEAL_PART_BODY.
func HasExplicitMark(field protoreflect.FieldDescriptor) bool {
	_, ok := rawMark(field)
	return ok
}

// PartOf returns the field's seal part. Unmarked, unspecified or unrecognized
// fields fail closed and return SEAL_PART_BODY so new fields are sealed by
// default at runtime.
func PartOf(field protoreflect.FieldDescriptor) pb.SealPart {
	if part, ok := rawMark(field); ok {
		return part
	}
	return pb.SealPart_SEAL_PART_BODY
}

// ScopeOf returns the content-key scope declared on md via
// (bossanova.v1.seal_scope). Unset or SEAL_SCOPE_UNSPECIFIED defaults to
// SEAL_SCOPE_ORGANIZATION so existing sealed roots keep using an organization
// key.
func ScopeOf(md protoreflect.MessageDescriptor) pb.SealScope {
	if md == nil {
		return pb.SealScope_SEAL_SCOPE_ORGANIZATION
	}
	opts := md.Options()
	if opts == nil || !proto.HasExtension(opts, pb.E_SealScope) {
		return pb.SealScope_SEAL_SCOPE_ORGANIZATION
	}
	scope, ok := proto.GetExtension(opts, pb.E_SealScope).(pb.SealScope)
	if !ok || scope == pb.SealScope_SEAL_SCOPE_UNSPECIFIED {
		return pb.SealScope_SEAL_SCOPE_ORGANIZATION
	}
	return scope
}

func isWellKnownMessage(md protoreflect.MessageDescriptor) bool {
	return md != nil && strings.HasPrefix(string(md.FullName()), "google.protobuf.")
}

// SealedRoots walks all top-level and nested message descriptors in files
// (skipping synthetic map entries) and returns every sealed root sorted by
// proto full name.
func SealedRoots(files ...protoreflect.FileDescriptor) []protoreflect.MessageDescriptor {
	seen := make(map[protoreflect.FullName]struct{})
	var roots []protoreflect.MessageDescriptor
	for _, fd := range files {
		if fd == nil {
			continue
		}
		collectSealedRoots(fd.Messages(), seen, &roots)
	}
	slices.SortFunc(roots, func(a, b protoreflect.MessageDescriptor) int {
		return strings.Compare(string(a.FullName()), string(b.FullName()))
	})
	return roots
}

func collectSealedRoots(
	msgs protoreflect.MessageDescriptors,
	seen map[protoreflect.FullName]struct{},
	out *[]protoreflect.MessageDescriptor,
) {
	for i := 0; i < msgs.Len(); i++ {
		md := msgs.Get(i)
		if md.IsMapEntry() {
			continue
		}
		if IsSealedRoot(md) {
			if _, ok := seen[md.FullName()]; !ok {
				seen[md.FullName()] = struct{}{}
				*out = append(*out, md)
			}
		}
		if nested := md.Messages(); nested.Len() > 0 {
			collectSealedRoots(nested, seen, out)
		}
	}
}

// UnmarkedFields walks every message in roots and every message reachable
// through a SEAL_PART_HEADER message field (skipping well-known
// google.protobuf.* types and handling cycles). It returns a sorted list of
// diagnostics for fields lacking an explicit HEADER or BODY mark. Body-marked
// subtrees are sealed whole and are not traversed.
func UnmarkedFields(roots []protoreflect.MessageDescriptor) []string {
	visited := make(map[protoreflect.FullName]struct{})
	var problems []string
	for _, root := range roots {
		walkUnmarked(root, visited, &problems)
	}
	slices.Sort(problems)
	return problems
}

func walkUnmarked(
	md protoreflect.MessageDescriptor,
	visited map[protoreflect.FullName]struct{},
	problems *[]string,
) {
	if md == nil || md.IsMapEntry() || isWellKnownMessage(md) {
		return
	}
	if _, ok := visited[md.FullName()]; ok {
		return
	}
	visited[md.FullName()] = struct{}{}

	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		part, ok := rawMark(fd)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s.%s has no (bossanova.v1.seal) mark", md.FullName(), fd.Name()))
			continue
		}
		if part != pb.SealPart_SEAL_PART_HEADER {
			continue
		}
		walkHeaderField(fd, visited, problems)
	}
}

func walkHeaderField(
	fd protoreflect.FieldDescriptor,
	visited map[protoreflect.FullName]struct{},
	problems *[]string,
) {
	if fd.IsMap() {
		if val := fd.MapValue(); val.Kind() == protoreflect.MessageKind {
			walkUnmarked(val.Message(), visited, problems)
		}
		return
	}
	if fd.Kind() == protoreflect.MessageKind {
		walkUnmarked(fd.Message(), visited, problems)
	}
}
