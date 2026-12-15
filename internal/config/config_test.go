package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/config"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMissingFileGivesDefaultsWithEverythingOff(t *testing.T) {
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(cfg.Board.DoingTimeout) != 72*time.Hour {
		t.Errorf("doing timeout = %v", cfg.Board.DoingTimeout)
	}
	if cfg.Modules != (config.Modules{}) {
		t.Errorf("a module is on by default: %+v", cfg.Modules)
	}
	if cfg.Web.Enabled || cfg.Metrics.Enabled || cfg.Mesh.Enabled {
		t.Error("nothing may listen on the network by default")
	}
}

func TestLoadReadsFriendlyDurationsAndSpaces(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "config.yaml"), `
board:
  doing_timeout: 2d
spaces:
  work: [/src/work]
modules:
  auto_record: true
`)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(cfg.Board.DoingTimeout) != 48*time.Hour {
		t.Errorf("doing timeout = %v", cfg.Board.DoingTimeout)
	}
	if !cfg.Modules.AutoRecord {
		t.Error("auto_record not read")
	}
	if got := cfg.SpacesFor("/src/work/gantry"); len(got) != 1 || got[0] != "work" {
		t.Errorf("SpacesFor = %v", got)
	}
	if got := cfg.SpacesFor("/src/workshop"); len(got) != 0 {
		t.Errorf("a sibling folder with a shared prefix matched: %v", got)
	}
}

func TestLoadRejectsTypos(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "config.yaml"), "board:\n  doing_timout: 2d\n")
	if _, err := config.Load(home); err == nil {
		t.Fatal("a misspelt field was accepted")
	}
}

func TestRepoConfigOverridesTimeout(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".herd", "config.yaml"), "doing_timeout: 1d\nspaces: [personal]\n")
	r, err := config.LoadRepo(repo)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	if got := cfg.DoingTimeoutFor(r); got != 24*time.Hour {
		t.Errorf("timeout = %v, want 24h", got)
	}
	if got := cfg.DoingTimeoutFor(config.Repo{}); got != 72*time.Hour {
		t.Errorf("default timeout = %v, want 72h", got)
	}
}

func TestHomeHonoursEnv(t *testing.T) {
	t.Setenv("HERD_HOME", "/tmp/herd-test-home")
	if h, _ := config.Home(); h != "/tmp/herd-test-home" {
		t.Fatalf("Home() = %q", h)
	}
}

func TestPluginFolderDefaultsUnderHomeWithOrWithoutAFile(t *testing.T) {
	home := t.TempDir()
	cfg, err := config.Load(home)
	if err != nil || cfg.Plugins.Dir != filepath.Join(home, "plugins") {
		t.Fatalf("no file: %q, %v", cfg.Plugins.Dir, err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("git:\n  fetch: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(home)
	if err != nil || cfg.Plugins.Dir != filepath.Join(home, "plugins") {
		t.Fatalf("with file: %q, %v", cfg.Plugins.Dir, err)
	}
}

func TestNoteTogglesDefaultOnAndCanBeSwitchedOff(t *testing.T) {
	if n := config.Default().Notes; !n.Show || !n.Nest || !n.FreeFloating || !n.FromTools {
		t.Fatalf("defaults: %+v", n)
	}
	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte("notes:\n  from_tools: false\n"), 0o600)
	cfg, err := config.Load(home)
	if err != nil || cfg.Notes.FromTools || !cfg.Notes.Show {
		t.Fatalf("got %+v, %v", cfg.Notes, err)
	}
}

func TestExplicitReposAreListedWithHomeExpanded(t *testing.T) {
	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte("git:\n  repos: [\"~/code/gantry\", /srv/lab]\n"), 0o600)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Git.RepoPaths()
	if len(got) != 2 || got[0] != config.ExpandHome("~/code/gantry") || got[1] != "/srv/lab" || strings.HasPrefix(got[0], "~") {
		t.Fatalf("got %v", got)
	}
}

func TestNudgeTimesAreChecked(t *testing.T) {
	for _, bad := range []string{
		"nudges:\n  quiet_hours: 6pm-8am\n",
		"nudges:\n  digest_time: 9am\n",
		"nudges:\n  space_quiet_hours:\n    work: sometimes\n",
	} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(home); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	home := t.TempDir()
	good := "nudges:\n  digest_time: \"09:00\"\n  quiet_hours: 18:00-08:30\n  space_quiet_hours:\n    work: weekends\n"
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(good), 0o600)
	if _, err := config.Load(home); err != nil {
		t.Fatal(err)
	}
}

func TestWebHostsAreRead(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "config.yaml"), `
web:
  enabled: true
  hosts: [herd.example.ts.net]
`)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Web.Enabled || cfg.Web.Addr != "127.0.0.1:7070" || len(cfg.Web.Hosts) != 1 {
		t.Fatalf("web = %+v", cfg.Web)
	}
}

func TestToolSourceFoldersAreExpanded(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, "config.yaml"), `
sources:
  claude_code:
    enabled: true
    dir: ~/elsewhere/claude
  codex:
    enabled: true
`)
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Sources.ClaudeCode.Enabled || cfg.Sources.ClaudeCode.Dir != config.ExpandHome("~/elsewhere/claude") || !cfg.Sources.Codex.Enabled || cfg.Sources.Codex.Dir != "" || cfg.Sources.Cursor.Enabled {
		t.Fatalf("sources = %+v", cfg.Sources)
	}
}

func TestSaveAndLoadUnexpandedRoundTrip(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Modules.QuickCapture = true
	cfg.Modules.Timebox = true
	cfg.Scan.Paths = []string{"~/code"}
	cfg.Nudges.DigestTime = "09:00"
	cfg.Notes.FromTools = false

	if err := config.Save(home, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatalf("LoadUnexpanded: %v", err)
	}
	if !raw.Modules.QuickCapture || !raw.Modules.Timebox || raw.Notes.FromTools {
		t.Fatalf("round-trip flags wrong: %+v %+v", raw.Modules, raw.Notes)
	}
	if len(raw.Scan.Paths) != 1 || raw.Scan.Paths[0] != "~/code" {
		t.Fatalf("unexpanded path clobbered: %v", raw.Scan.Paths)
	}
	expanded, err := config.Load(home)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(expanded.Scan.Paths) != 1 || expanded.Scan.Paths[0] != config.ExpandHome("~/code") {
		t.Fatalf("expanded path wrong: %v", expanded.Scan.Paths)
	}
}

func TestSaveRejectsInvalidConfig(t *testing.T) {
	home := t.TempDir()
	cfg := config.Default()
	cfg.Nudges.DigestTime = "not-a-time"
	if err := config.Save(home, cfg); err == nil {
		t.Fatal("expected Save to reject invalid digest_time")
	}
	if _, err := config.ParseYAML("board:\n  unknown_field: 1\n"); err == nil {
		t.Fatal("expected ParseYAML to reject unknown field")
	}
}

func TestLLMAPIKeyResolutionAndSafeStorage(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{
		"MY_LLM_KEY":       "sk-from-custom-env",
		"HERD_LLM_API_KEY": "sk-from-default-env",
	}
	getenv := func(k string) string { return env[k] }

	// Falls back to HERD_LLM_API_KEY when no file and no api_key_env.
	if val, src := config.ResolveLLMAPIKey(home, config.LLM{}, getenv); val != "sk-from-default-env" || src != "env:HERD_LLM_API_KEY" {
		t.Fatalf("default env = (%q, %q)", val, src)
	}
	// Custom api_key_env takes precedence over default env.
	if val, src := config.ResolveLLMAPIKey(home, config.LLM{APIKeyEnv: "MY_LLM_KEY"}, getenv); val != "sk-from-custom-env" || src != "env:MY_LLM_KEY" {
		t.Fatalf("custom env = (%q, %q)", val, src)
	}
	// Saved secret file has 0600 permissions and takes precedence.
	if err := config.SaveLLMAPIKey(home, "sk-stored-secret"); err != nil {
		t.Fatalf("SaveLLMAPIKey: %v", err)
	}
	info, err := os.Stat(filepath.Join(home, "secrets", "llm_api_key"))
	if err != nil {
		t.Fatalf("stat secret: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("secret perms = %o, want 0600", info.Mode().Perm())
	}
	if val, src := config.ResolveLLMAPIKey(home, config.LLM{APIKeyEnv: "MY_LLM_KEY"}, getenv); val != "sk-stored-secret" || src != "stored" {
		t.Fatalf("stored = (%q, %q)", val, src)
	}
	// Clearing removes the file and falls back to env.
	if err := config.SaveLLMAPIKey(home, ""); err != nil {
		t.Fatalf("clear key: %v", err)
	}
	if val, src := config.ResolveLLMAPIKey(home, config.LLM{APIKeyEnv: "MY_LLM_KEY"}, getenv); val != "sk-from-custom-env" || src != "env:MY_LLM_KEY" {
		t.Fatalf("after clear = (%q, %q)", val, src)
	}
}

func TestGitPinnedAndHiddenMatchExpandedPaths(t *testing.T) {
	g := config.Git{
		Pinned: []string{"~/code/herd"},
		Hidden: []string{"~/code/archive"},
	}
	if !g.IsPinned(config.ExpandHome("~/code/herd")) || !g.IsPinned("~/code/herd") {
		t.Fatal("expected ~/code/herd to match IsPinned")
	}
	if g.IsPinned("~/code/other") {
		t.Fatal("unexpected IsPinned match")
	}
	if !g.IsHidden(config.ExpandHome("~/code/archive")) || !g.IsHidden("~/code/archive") {
		t.Fatal("expected ~/code/archive to match IsHidden")
	}
}
