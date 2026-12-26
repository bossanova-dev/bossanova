package projectconfig

import (
	"fmt"
	"os"
)

// ReadCarryOver preserves, on re-export, what only the file holds: the slug,
// the setup decisions and the archive section.
func ReadCarryOver(path string) (string, *Setup, *Archive, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, nil, ""
	}
	cfg, _, err := Decode(data)
	if err != nil {
		return "", nil, nil, fmt.Sprintf("%s could not be read (%v); its project slug, setup decisions and archive section are not reused", path, err)
	}
	return cfg.Project, cfg.Setup.Clone(), cfg.Archive.Clone(), ""
}
