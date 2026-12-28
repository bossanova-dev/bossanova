package agentruntime

import (
	"os"
	"strconv"
	"strings"
)

// FileRevision names the present state of the files a transcript is read from,
// without reading them: it changes whenever one is written, added or removed.
// It is empty when the first file is absent, since there is no transcript then.
// Take it before reading, so a line written meanwhile changes the next one.
func FileRevision(paths ...string) string {
	states := make([]string, len(paths))
	for i, path := range paths {
		info, err := os.Stat(path)
		switch {
		case err == nil:
			states[i] = strconv.FormatInt(info.Size(), 36) + "-" + strconv.FormatInt(info.ModTime().UnixNano(), 36)
		case i == 0:
			return ""
		}
	}
	return strings.Join(states, ".")
}
