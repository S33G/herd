package core_test

import (
	"testing"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func TestReviewsWaitingOnYouAreNeedsYou(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	url := "https://github.com/o/r/pull/12"
	ev := contract.Event{
		Kind: contract.EventReview, Source: "github", Session: url, URL: url,
		Title: "Review #12: Fix login (o/r)", Subject: contract.ReviewWaiting, Time: r.clock.Now(),
	}

	rec, err := r.core.Record(ctx, ev)
	if err != nil || rec.Item == nil {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	it := *rec.Item
	if it.State != lifecycle.NeedsYou || it.Origin != item.Auto || it.Author != "tool:github" || it.Links["url"] != url || it.Title != ev.Title {
		t.Fatalf("review task = %+v", it)
	}
	if again, err := r.core.Record(ctx, ev); err != nil || again.Item == nil || again.Item.ID != it.ID {
		t.Fatalf("second sight = %+v, %v", again, err)
	}
	if tasks, _ := r.core.List(ctx, contract.Filter{Type: item.Task}); len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}

	ev.Subject = contract.ReviewDone
	if _, err := r.core.Record(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.core.Get(ctx, it.ShortID()); got.State != lifecycle.Done {
		t.Fatalf("after the review was done, state = %s", got.State)
	}

	ev.Subject = contract.ReviewWaiting // asked again
	if _, err := r.core.Record(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.core.Get(ctx, it.ShortID()); got.State != lifecycle.NeedsYou {
		t.Fatalf("asked again, state = %s", got.State)
	}
}

func TestReviewsLeaveWhatYouDecided(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	ev := contract.Event{Kind: contract.EventReview, Source: "gitlab", Session: "g/r!3", URL: "https://gitlab.com/g/r/-/merge_requests/3", Title: "Review !3: Bump (g/r)", Time: r.clock.Now()}
	rec, err := r.core.Record(ctx, ev)
	if err != nil || rec.Item == nil {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	id := rec.Item.ShortID()
	if _, err := r.core.Move(ctx, id, lifecycle.GoingCold, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Move(ctx, id, lifecycle.Dropped, "not mine"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{contract.ReviewDone, contract.ReviewWaiting} {
		ev.Subject = s
		if _, err := r.core.Record(ctx, ev); err != nil {
			t.Fatal(err)
		}
		if got, _ := r.core.Get(ctx, id); got.State != lifecycle.Dropped {
			t.Fatalf("after %s, a dropped review is %s", s, got.State)
		}
	}

	// Dismissed from the Noticed card: it doesn't come back.
	other := ev
	other.Session, other.Title, other.Subject = "g/r!4", "Review !4: Docs (g/r)", contract.ReviewWaiting
	rec, _ = r.core.Record(ctx, other)
	if err := r.core.DismissAuto(ctx, rec.Item.ShortID()); err != nil {
		t.Fatal(err)
	}
	if back, err := r.core.Record(ctx, other); err != nil || back.Item != nil {
		t.Fatalf("a dismissed review came back: %+v, %v", back, err)
	}
}

func TestReviewsNeedAKeyAndATitle(t *testing.T) {
	r := newRig(t)
	for _, ev := range []contract.Event{
		{Kind: contract.EventReview, Source: "github", Title: "x"},
		{Kind: contract.EventReview, Source: "github", Session: "k"},
		{Kind: contract.EventReview, Session: "k", Title: "x"},
	} {
		if _, err := r.core.Record(t.Context(), ev); err == nil {
			t.Errorf("accepted %+v", ev)
		}
	}
}
