package state_test

import (
	"testing"
	"time"

	"herd/internal/state"
)

func TestLooseEndsGroupByRepoAndBranch(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	first := state.LooseEnd{Kind: "commit", Repo: "/r", Branch: "fix/x", Commit: "a1", Subject: "one", At: t0}
	if err := db.AddLooseEnd(ctx, first); err != nil {
		t.Fatal(err)
	}
	_ = db.AddLooseEnd(ctx, state.LooseEnd{Kind: "commit", Repo: "/r", Branch: "fix/x", Commit: "a2", Subject: "two", At: t0.Add(time.Hour)})
	_ = db.AddLooseEnd(ctx, state.LooseEnd{Kind: "push", Repo: "/r", Branch: "other", Commit: "b1", At: t0.Add(2 * time.Hour)})
	got, err := db.LooseEnds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	// Newest first.
	if got[0].Branch != "other" || got[1].Branch != "fix/x" {
		t.Fatalf("order = %+v", got)
	}
	x := got[1]
	if x.Count != 2 || x.Subject != "two" || x.Commit != "a2" || !x.First.Equal(t0) || !x.At.Equal(t0.Add(time.Hour)) || len(x.ID) != 10 {
		t.Fatalf("grouped = %+v", x)
	}
	if x.ID != state.LooseEndID("/r", "fix/x") {
		t.Fatalf("id %q isn't stable", x.ID)
	}
}

func TestDismissedLooseEndsStayQuiet(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	le := state.LooseEnd{Kind: "commit", Repo: "/r", Branch: "spike", At: t0}
	_ = db.AddLooseEnd(ctx, le)
	id := state.LooseEndID("/r", "spike")
	if ok, err := db.DismissLooseEnd(ctx, id); err != nil || !ok {
		t.Fatalf("dismiss: %v %v", ok, err)
	}
	// More work on a dismissed branch doesn't bring it back.
	le.At = t0.Add(time.Hour)
	_ = db.AddLooseEnd(ctx, le)
	if got, _ := db.LooseEnds(ctx); len(got) != 0 {
		t.Fatalf("dismissed loose end came back: %+v", got)
	}
	if ok, _ := db.DismissLooseEnd(ctx, "nope"); ok {
		t.Fatal("dismissed something that isn't there")
	}
}

func TestGetAndClearALooseEnd(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	_ = db.AddLooseEnd(ctx, state.LooseEnd{Kind: "commit", Repo: "/r", Branch: "b", At: t0})
	id := state.LooseEndID("/r", "b")
	le, ok, err := db.LooseEndByID(ctx, id)
	if err != nil || !ok || le.Repo != "/r" {
		t.Fatalf("get: %+v %v %v", le, ok, err)
	}
	if err := db.ClearLooseEnd(ctx, "/r", "b"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.LooseEndByID(ctx, id); ok {
		t.Fatal("cleared loose end still there")
	}
}
