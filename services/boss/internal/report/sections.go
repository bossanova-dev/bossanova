package report

import (
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var sectionTitles = [...]string{
	"Client identity", "Current session", "Session summaries", "Daemon statuses",
	"Boss log tail", "Bossd log tail", "Recent agent turns",
}

// Section holds a frozen context fragment and the JSON the user approves.
// An unavailable fragment is never included, even if Included is set.
type Section struct {
	Title    string
	Text     string
	Included bool
	Err      error
	context  *pb.ReportContext
}

func newSection(title string, part *pb.ReportContext, err error) Section {
	s := Section{Title: title, Err: err}
	if err != nil {
		return s
	}
	s.context = proto.CloneOf(part)
	text, err := protojson.Marshal(s.context)
	s.Text, s.Err = string(text), err
	return s
}

// BuildContext includes only the frozen fragments the user approved.
func BuildContext(sections []Section) *pb.ReportContext {
	result := &pb.ReportContext{}
	for _, section := range sections {
		if section.Included && section.Err == nil && section.context != nil {
			proto.Merge(result, section.context)
		}
	}
	return result
}
