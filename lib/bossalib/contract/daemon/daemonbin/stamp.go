package daemonbin

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
)

// StampName is the file beside the staged binary that records what Stage
// copied. It lets Inspect and NeedsStage tell "same bytes" from two stats
// instead of hashing two bossd binaries of tens of megabytes on every command.
const StampName = "bossd.stamp"

// stagedStamp identifies the exact source and staged files whose contents were
// hashed equal. It vouches only while both files still look the way they did
// then, so replacing either one invalidates it and the hash comparison runs.
type stagedStamp struct {
	SourcePath    string `json:"source_path"`
	SourceSize    int64  `json:"source_size"`
	SourceMtimeNS int64  `json:"source_mtime_ns"`
	StagedSize    int64  `json:"staged_size"`
	StagedMtimeNS int64  `json:"staged_mtime_ns"`
	SHA256        string `json:"sha256"`
}

func stampPath(stagedPath string) string {
	return filepath.Join(filepath.Dir(stagedPath), StampName)
}

func newStagedStamp(sourcePath string, sourceInfo, stagedInfo fs.FileInfo, sum string) stagedStamp {
	return stagedStamp{
		SourcePath:    sourcePath,
		SourceSize:    sourceInfo.Size(),
		SourceMtimeNS: sourceInfo.ModTime().UnixNano(),
		StagedSize:    stagedInfo.Size(),
		StagedMtimeNS: stagedInfo.ModTime().UnixNano(),
		SHA256:        sum,
	}
}

// stampVouches reports whether the stamp beside stagedPath records these two
// files, as they are now, as having identical contents.
func stampVouches(sourcePath, stagedPath string, sourceInfo, stagedInfo fs.FileInfo) bool {
	data, err := os.ReadFile(stampPath(stagedPath))
	if err != nil {
		return false
	}
	var stamp stagedStamp
	if json.Unmarshal(data, &stamp) != nil || stamp.SHA256 == "" {
		return false
	}
	return stamp == newStagedStamp(sourcePath, sourceInfo, stagedInfo, stamp.SHA256)
}

// writeStamp records the stamp atomically. It is best effort: without a stamp
// the comparison simply hashes, so a failure here must never fail the caller.
func writeStamp(stagedPath string, stamp stagedStamp) {
	data, err := json.Marshal(stamp)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(stagedPath), ".bossd-stamp-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil || os.Rename(tmpName, stampPath(stagedPath)) != nil {
		_ = os.Remove(tmpName)
	}
}

// recordMatch stamps a source/staged pair a caller has just hashed equal.
func recordMatch(sourcePath, stagedPath, sum string, sourceInfo, stagedInfo fs.FileInfo) {
	writeStamp(stagedPath, newStagedStamp(sourcePath, sourceInfo, stagedInfo, sum))
}
