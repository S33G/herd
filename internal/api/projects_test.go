package api_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
)

func TestProjectsWatchUnwatchUnhideAndPin(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	repo := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	// Watch a project.
	if err := c.WatchProject(ctx, repo); err != nil {
		t.Fatalf("WatchProject: %v", err)
	}
	ps, err := c.Projects(ctx)
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if len(ps) != 1 || ps[0].Path != repo || !ps[0].Watched || ps[0].Hidden || ps[0].Pinned {
		t.Fatalf("after watch = %+v", ps)
	}

	// Pin it.
	if err := c.PinProject(ctx, repo, true); err != nil {
		t.Fatalf("PinProject: %v", err)
	}
	ps, _ = c.Projects(ctx)
	if !ps[0].Pinned {
		t.Fatalf("expected pinned, got %+v", ps[0])
	}

	// Unwatch (hide) it.
	if err := c.UnwatchProject(ctx, repo); err != nil {
		t.Fatalf("UnwatchProject: %v", err)
	}
	ps, _ = c.Projects(ctx)
	if len(ps) != 1 || !ps[0].Hidden || ps[0].Watched || ps[0].Pinned {
		t.Fatalf("after unwatch = %+v", ps)
	}

	// Unhide it.
	if err := c.UnhideProject(ctx, repo); err != nil {
		t.Fatalf("UnhideProject: %v", err)
	}
	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if disk.Git.IsHidden(repo) {
		t.Fatalf("repo still hidden on disk: %+v", disk.Git.Hidden)
	}
}

func TestConfigLLMAPIKeyNeverLeakedInGETOrYAML(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	got, err := c.Config(ctx)
	if err != nil {
		t.Fatal(err)
	}
	upd := got.Config
	upd.LLM.URL = "http://127.0.0.1:11434"
	upd.LLM.Model = "llama3.2"
	upd.LLM.APIKeyEnv = "MY_CUSTOM_LLM_KEY"
	upd.LLM.APIKey = "sk-super-secret-value"

	res, err := c.UpdateConfig(ctx, api.UpdateConfigRequest{Config: &upd})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if !res.Config.LLM.APIKeySet || res.Config.LLM.APIKeySource != "stored" {
		t.Fatalf("LLM status = %+v", res.Config.LLM)
	}
	if res.Config.LLM.APIKey != "" || strings.Contains(res.YAML, "sk-super-secret-value") {
		t.Fatalf("secret leaked in response or YAML!")
	}

	// Clear the stored key.
	upd2 := res.Config
	upd2.LLM.ClearAPIKey = true
	res2, err := c.UpdateConfig(ctx, api.UpdateConfigRequest{Config: &upd2})
	if err != nil {
		t.Fatalf("clear key: %v", err)
	}
	if res2.Config.LLM.APIKeySet {
		t.Fatalf("expected api_key_set=false after clear, got %+v", res2.Config.LLM)
	}
}

func TestItemIncludesFilePath(t *testing.T) {
	ctx := t.Context()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	added, err := c.Add(ctx, api.AddRequest{Title: "My plan", Body: "## Plan\n- step 1"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(ctx, added.ShortID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FilePath == "" || !strings.HasSuffix(got.FilePath, ".md") {
		t.Fatalf("FilePath = %q, want .md path", got.FilePath)
	}
}
