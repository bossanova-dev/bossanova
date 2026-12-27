package cloudrpc

import (
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// formatRepairLogPaths puts the host before each log path.
func formatRepairLogPaths(logs []*pb.RepairLogSnapshot) []*pb.RepairLogSnapshot {
	out := make([]*pb.RepairLogSnapshot, len(logs))
	for i, l := range logs {
		if l == nil {
			continue
		}
		cloned := proto.CloneOf(l)
		if h := cloned.GetHostname(); h != "" && cloned.GetPath() != "" {
			cloned.Path = "[" + h + "] " + cloned.GetPath()
		}
		out[i] = cloned
	}
	return out
}
