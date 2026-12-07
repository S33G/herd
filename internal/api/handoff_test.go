package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
)

func TestSendToToolOverTheAPI(t *testing.T) {
	repo, out := t.TempDir(), t.TempDir()
	co := newCoreWith(t, func(o *core.Options) {
		o.Handoff = true
		o.HandoffDir = out
		o.WatchedRepos = func() []string { return []string{repo} }
	})
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Ops API plan"})

	targets, err := c.HandoffTargets(ctx)
	if err != nil || strings.Join(targets, ",") != "clipboard,editor,file" {
		t.Fatalf("targets = %v, %v", targets, err)
	}
	ex, err := c.Export(ctx, it.ShortID)
	if err != nil || !strings.HasPrefix(ex.Name, "ops-api-plan--") || !strings.Contains(ex.Markdown, "title: Ops API plan") {
		t.Fatalf("export = %+v, %v", ex, err)
	}
	got, err := c.Send(ctx, it.ShortID, api.SendRequest{Target: "file"})
	if err != nil || filepath.Dir(got.Result) != out {
		t.Fatalf("send = %+v, %v", got, err)
	}
	if b, _ := os.ReadFile(got.Result); string(b) != ex.Markdown {
		t.Fatal("the file isn't the export")
	}
	var se *api.StatusError
	for target, code := range map[string]int{"clipboard": http.StatusBadRequest, "fax": http.StatusNotFound} {
		if _, err := c.Send(ctx, it.ShortID, api.SendRequest{Target: target}); !errors.As(err, &se) || se.Code != code {
			t.Fatalf("%s: %v", target, err)
		}
	}
	if _, err := c.Send(ctx, it.ShortID, api.SendRequest{Target: "file", Dir: repo}); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Fatalf("into a repo: %v", err)
	}
}
