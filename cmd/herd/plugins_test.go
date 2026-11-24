package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"herd/internal/contract"
	"herd/internal/contract/fake"
	"herd/internal/plugin"
)

// TestMain lets this test binary act as a plugin for `herd plugins describe`.
func TestMain(m *testing.M) {
	if os.Getenv("HERD_TEST_PLUGIN") != "" {
		if err := plugin.Serve(fake.NewRecorder(contract.OutcomeDelivered)); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// exe adds the executable suffix plugins need on Windows.
func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func copySelf(t *testing.T, dst string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(exe) //nolint:gosec // our own test binary
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()                                             //nolint:errcheck // test
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o700) //nolint:gosec // must be executable
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPluginsListsWhatIsInTheSlot(t *testing.T) {
	home := shortHome(t)
	dir := filepath.Join(home, "plugins")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, exe("slack")), []byte("x"), 0o700) //nolint:gosec // test
	out, errOut, code := herd(t, home, "plugins")
	if code != 0 || !strings.Contains(out, "slack") || !strings.Contains(out, "discovered") {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
}

func TestPluginsDescribeRunsTheBinaryOnRequest(t *testing.T) {
	home := shortHome(t)
	dir := filepath.Join(home, "plugins")
	_ = os.MkdirAll(dir, 0o700)
	copySelf(t, filepath.Join(dir, exe("recorder")))
	t.Setenv("HERD_TEST_PLUGIN", "1")

	out, errOut, code := herd(t, home, "plugins", "describe", "recorder")
	if code != 0 || !strings.Contains(out, "versions: 1") || !strings.Contains(out, "sink") || !strings.Contains(out, "sha256:") {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
	if _, _, code := herd(t, home, "plugins", "describe", "nope"); code != 1 {
		t.Fatalf("unknown plugin: code %d", code)
	}
}
