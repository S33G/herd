package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Candidate is a binary found in the plugin folder.
type Candidate struct {
	Name   string
	Path   string
	SHA256 string
}

// Discover lists the executables in dir. A missing folder has none.
func Discover(dir string) ([]Candidate, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if runtime.GOOS == "windows" {
			if !strings.EqualFold(filepath.Ext(name), ".exe") {
				continue
			}
			name = strings.TrimSuffix(name, filepath.Ext(name))
		} else if info.Mode().Perm()&0o111 == 0 {
			continue
		}
		path := filepath.Join(dir, e.Name())
		sum, err := fileSHA256(path)
		if err != nil {
			return nil, err
		}
		out = append(out, Candidate{Name: name, Path: path, SHA256: sum})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a file in the plugin folder
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Status is what Herd will do with a discovered plugin.
type Status string

// Statuses.
const (
	// Discovered plugins are shown but never run.
	Discovered Status = "discovered"
	// Enabled plugins run.
	Enabled Status = "enabled"
	// Refused plugins are enabled in config but their binary doesn't
	// match the pinned checksum.
	Refused Status = "refused"
)

// Check applies the config's enable list, a map of plugin name to the
// SHA-256 of the binary that was enabled. It says why a plugin is refused.
func Check(c Candidate, enabled map[string]string) (Status, string) {
	pin, ok := enabled[c.Name]
	if !ok {
		return Discovered, ""
	}
	pin = strings.ToLower(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(pin)), "sha256:"))
	switch {
	case pin == "":
		return Refused, fmt.Sprintf("enabled without a checksum; pin it with sha256: %s", c.SHA256)
	case pin != c.SHA256:
		return Refused, fmt.Sprintf("binary changed since it was enabled (now %s); check it and update the pin", c.SHA256)
	default:
		return Enabled, ""
	}
}
