// Package linearurl reads the Linear compatible API a repo declares in
// .boss-skills.json (trackerConfig.linear.apiUrl) and decides whether the
// repo's stored Linear key may be used with it.
package linearurl

import (
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// EnvVar is the environment variable that carries the API URL to a process.
const EnvVar = "LINEAR_API_ENDPOINT"

const (
	configFilename = ".boss-skills.json"
	maxConfigBytes = 1 << 20
)

// Config is what a repo's .boss-skills.json says about its API URL.
type Config struct {
	// URL is set only when the declared value is usable: https, a host and no
	// userinfo.
	URL string
	// Declared reports that the apiUrl key is present, usable or not.
	Declared bool
}

// Read returns the config of the repo checked out at repoDir. An empty repoDir
// and a missing, unreadable, non-regular, oversized or malformed file declare
// nothing.
func Read(repoDir string) Config {
	var doc struct {
		TrackerConfig struct {
			Linear map[string]json.RawMessage `json:"linear"`
		} `json:"trackerConfig"`
	}
	if json.Unmarshal(readConfigFile(repoDir), &doc) != nil {
		return Config{}
	}
	raw, ok := doc.TrackerConfig.Linear["apiUrl"]
	if !ok {
		return Config{}
	}
	return Config{URL: usableURL(raw), Declared: true}
}

// Endpoint applies repo trust. It returns the repo's URL when a trusted repo
// declares a usable one, and withhold when the stored key must go to no host:
// the repo declares a URL but is untrusted or the URL is unusable. Both are
// zero when the repo declares nothing.
func (c Config) Endpoint(trusted bool) (endpoint string, withhold bool) {
	switch {
	case !c.Declared:
		return "", false
	case !trusted || c.URL == "":
		return "", true
	}
	return c.URL, false
}

// WebHost returns the host that serves the issue pages of the declared API:
// URL's host, lowercase and without a port, less a leading "api" label or "api-"
// prefix when it has three or more labels. It is "" when URL is.
func (c Config) WebHost() string {
	u, err := url.Parse(c.URL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	first, rest, _ := strings.Cut(host, ".")
	switch {
	case !strings.Contains(rest, "."):
		return host
	case first == "api":
		return rest
	}
	return strings.TrimPrefix(host, "api-")
}

func usableURL(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	value = strings.TrimSpace(value)
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return ""
	}
	return value
}

func readConfigFile(repoDir string) []byte {
	if strings.TrimSpace(repoDir) == "" {
		return nil
	}
	path := filepath.Join(repoDir, configFilename)
	// Stat first: opening a fifo would block.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxConfigBytes {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return readBounded(f)
}

// readBounded returns nil when r holds more than maxConfigBytes. The size Stat
// reports is no bound: a procfs file reports zero.
func readBounded(r io.Reader) []byte {
	data, err := io.ReadAll(io.LimitReader(r, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return nil
	}
	return data
}
