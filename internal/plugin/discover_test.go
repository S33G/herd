package plugin_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"herd/internal/plugin"
)

func writeExe(t *testing.T, dir, name, content string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o700); err != nil { //nolint:gosec // test binaries must be executable
		t.Fatal(err)
	}
	return p
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestDiscoverFindsExecutablesOnly(t *testing.T) {
	dir := t.TempDir()
	writeExe(t, dir, "prometheus", "binary one")
	writeExe(t, dir, "slack", "binary two")
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("docs"), 0o600)
	_ = os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, ".hidden"), []byte("x"), 0o700) //nolint:gosec // test

	got, err := plugin.Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "prometheus" || got[1].Name != "slack" {
		t.Fatalf("got %+v", got)
	}
	if got[0].SHA256 != sum("binary one") {
		t.Errorf("checksum = %s", got[0].SHA256)
	}
}

func TestDiscoverInAMissingFolderFindsNothing(t *testing.T) {
	got, err := plugin.Discover(filepath.Join(t.TempDir(), "nope"))
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestCheckAppliesTheEnableListAndPins(t *testing.T) {
	dir := t.TempDir()
	writeExe(t, dir, "prometheus", "binary one")
	found, _ := plugin.Discover(dir)
	c := found[0]

	cases := []struct {
		name    string
		enabled map[string]string
		want    plugin.Status
	}{
		{"not enabled", nil, plugin.Discovered},
		{"enabled and pinned", map[string]string{"prometheus": sum("binary one")}, plugin.Enabled},
		{"pin with a prefix, any case", map[string]string{"prometheus": "sha256:" + strings.ToUpper(sum("binary one"))}, plugin.Enabled},
		{"binary changed", map[string]string{"prometheus": sum("an older build")}, plugin.Refused},
		{"enabled with no pin", map[string]string{"prometheus": ""}, plugin.Refused},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, why := plugin.Check(c, tc.enabled)
			if st != tc.want {
				t.Fatalf("status %s (%s), want %s", st, why, tc.want)
			}
			if st == plugin.Refused && why == "" {
				t.Fatal("refused without a reason")
			}
		})
	}
}
