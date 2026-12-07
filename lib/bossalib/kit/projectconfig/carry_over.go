package projectconfig

import (
	"fmt"
	"os"
)

// ReadCarryOver preserves the slug and setup decisions on re-export.
func ReadCarryOver(path string) (string, *Setup, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil, ""
	}
	cfg, _, err := Decode(data)
	if err != nil {
		return "", nil, fmt.Sprintf("%s could not be read (%v); its project slug and setup decisions are not reused", path, err)
	}
	return cfg.Project, cfg.Setup.Clone(), ""
}
