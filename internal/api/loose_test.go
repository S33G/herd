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
	if err := c.DismissLooseEnd(ctx, rec.LooseEnd); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-events:
		if ev.Kind != "loose_end.removed" || ev.ID != rec.LooseEnd {
			t.Fatalf("after dismiss got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no loose_end.removed event after dismiss")
	}
}

func TestDismissLooseEndsByRepoEndpoint(t *testing.T) {
	co := newCore(t)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	_, _ = co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/a", Branch: "b1"})
	_, _ = co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/a", Branch: "b2"})
	_, _ = co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/b", Branch: "b3"})

	n, err := c.DismissLooseEndsByRepo(ctx, "/code/a")
	if err != nil || n != 2 {
		t.Fatalf("dismiss by repo = %d, %v; want 2", n, err)
	}
	les, err := c.LooseEnds(ctx)
	if err != nil || len(les) != 1 || les[0].Repo != "/code/b" {
		t.Fatalf("remaining = %+v, %v", les, err)
	}
}

func TestAStartedTaskIsStreamedWithWhereItWas(t *testing.T) {
	co := newCore(t)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Ops", Links: map[string]string{"repo": "/code/x", "branch": "feat/ops"}})
	events, err := c.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/x", Branch: "feat/ops"})
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind != "item.started" {
				continue
			}
			if ev.ID != it.ID || ev.Item == nil || ev.Item.State != "moving" || ev.From != "captured" ||
				ev.Cause != "commit" || ev.Branch != "feat/ops" || ev.Repo != "/code/x" {
				t.Fatalf("got %+v", ev)
			}
			return
		case <-deadline:
			t.Fatal("no item.started event")
		}
	}
}
