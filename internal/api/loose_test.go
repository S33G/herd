package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/contract"
)

func TestLooseEnds(t *testing.T) {
	co := newCore(t)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	for _, b := range []string{"try-thing", "junk"} {
		if _, err := co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/x", Branch: b, Subject: "work on " + b}); err != nil {
			t.Fatal(err)
		}
	}
	les, err := c.LooseEnds(ctx)
	if err != nil || len(les) != 2 {
		t.Fatalf("list: %+v, %v", les, err)
	}
	byBranch := map[string]api.LooseEnd{}
	for _, le := range les {
		byBranch[le.Branch] = le
	}
	task, _ := c.Add(ctx, api.AddRequest{Title: "Try the thing"})
	linked, err := c.LinkLooseEnd(ctx, byBranch["try-thing"].ID, task.ShortID)
	if err != nil || linked.Links["branch"] != "try-thing" {
		t.Fatalf("link: %+v, %v", linked, err)
	}
	if err := c.DismissLooseEnd(ctx, byBranch["junk"].ID); err != nil {
		t.Fatal(err)
	}
	if les, _ := c.LooseEnds(ctx); len(les) != 0 {
		t.Fatalf("left over: %+v", les)
	}
	var se *api.StatusError
	if err := c.DismissLooseEnd(ctx, "nope"); !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Fatalf("unknown loose end: %v", err)
	}
}

func TestLooseEndsAndTouchesAreStreamed(t *testing.T) {
	co := newCore(t)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	events, err := c.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/x", Branch: "b"})
	select {
	case ev := <-events:
		if ev.Kind != "loose_end.added" || ev.ID != rec.LooseEnd {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
}
