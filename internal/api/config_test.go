package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/core"
)

func TestConfigEndpointGetAndUpdate(t *testing.T) {
	ctx := t.Context()

	// Without SetConfig, GET still reflects runtime module flags.
	c0Core := newCoreWith(t, func(o *core.Options) { o.QuickCapture = true })
	ts0 := httptest.NewServer(api.NewServer(c0Core, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(ts0.Close)
	c0 := api.NewClient(ts0.URL, ts0.Client())

	got0, err := c0.Config(ctx)
	if err != nil {
		t.Fatalf("Config(): %v", err)
	}
	if got0.Editable || !got0.Config.Modules.QuickCapture {
		t.Fatalf("default config response = %+v", got0)
	}

	// With SetConfig, GET returns editable config and PUT saves + hot-applies.
	home := t.TempDir()
	cfg := config.Default()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, cfg)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	c := api.NewClient(ts.URL, ts.Client())

	ev, err := c.Events(ctx)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}

	got, err := c.Config(ctx)
	if err != nil {
		t.Fatalf("Config(): %v", err)
	}
	if !got.Editable || got.Path != filepath.Join(home, "config.yaml") || !strings.Contains(got.YAML, "board:") {
		t.Fatalf("editable config = %+v", got)
	}

	// Toggle quick_capture (live, no restart required).
	upd := got.Config
	upd.Modules.QuickCapture = true
	upd.Notes.FromTools = false
	res, err := c.UpdateConfig(ctx, api.UpdateConfigRequest{Config: &upd})
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if !res.Config.Modules.QuickCapture || res.Config.Notes.FromTools || res.RestartRequired {
		t.Fatalf("after live update: %+v", res)
	}

	// SSE received config.changed.
	if e := <-ev; e.Kind != "config.changed" {
		t.Fatalf("event kind = %q, want config.changed", e.Kind)
	}

	// Capture now works live!
	if _, err := c.Capture(ctx, "live after config"); err != nil {
		t.Fatalf("Capture after enabling quick_capture: %v", err)
	}

	// Saved to disk.
	disk, err := config.LoadUnexpanded(home)
	if err != nil || !disk.Modules.QuickCapture || disk.Notes.FromTools {
		t.Fatalf("on disk = %+v, %v", disk, err)
	}

	// Spaces and project pins apply live.
	upd.Spaces = map[string][]string{"work": {"/code/work"}}
	upd.ProjectSpaces = map[string]string{"/code/app": "work"}
	if res, err := c.UpdateConfig(ctx, api.UpdateConfigRequest{Config: &upd}); err != nil || res.RestartRequired {
		t.Fatalf("spaces update = %+v, %v; want no restart", res, err)
	}

	// Toggling discovery marks RestartRequired = true.
	upd.Modules.Discovery = true
	res2, err := c.UpdateConfig(ctx, api.UpdateConfigRequest{Config: &upd})
	if err != nil {
		t.Fatalf("UpdateConfig discovery: %v", err)
	}
	if !res2.RestartRequired {
		t.Fatalf("expected RestartRequired when toggling discovery")
	}

	// Raw YAML update rejects typos with 400.
	bad := "board:\n  typo_field: 1\n"
	_, err = c.UpdateConfig(ctx, api.UpdateConfigRequest{YAML: &bad})
	var se *api.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 StatusError for bad YAML, got %v", err)
	}
}
