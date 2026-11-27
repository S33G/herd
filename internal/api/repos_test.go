package api_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
)

func TestReposAndTheirReview(t *testing.T) {
	found := []string{"/c/a"}
	co := newCoreWith(t, func(o *core.Options) { o.FindRepos = func() ([]string, error) { return found, nil } })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	if repos, err := c.Repos(ctx); err != nil || len(repos) != 0 {
		t.Fatalf("before a scan: %+v, %v", repos, err)
	}
	events, _ := c.Events(ctx)
	if err := c.Rescan(ctx); err != nil {
		t.Fatal(err)
	}
	found = append(found, "/c/b")
	_ = c.Rescan(ctx)
	select {
	case ev := <-events:
		if ev.Kind != "repo.added" || ev.ID != "/c/b" {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
	repos, _ := c.Repos(ctx)
	if len(repos) != 2 || !repos[0].Baseline || repos[1].Baseline || repos[0].Reviewed {
		t.Fatalf("repos = %+v", repos)
	}
	if err := c.ReviewRepos(ctx); err != nil {
		t.Fatal(err)
	}
	if repos, _ := c.Repos(ctx); !repos[0].Reviewed {
		t.Fatalf("not reviewed: %+v", repos)
	}
}
