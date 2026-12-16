package core_test

import (
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/lifecycle"
)

func TestAParkedTaskComesBackOnItsReturnDate(t *testing.T) {
	r := newRig(t) // 24 Nov 09:00
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Card valuation"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Parked, "")
	if _, err := r.core.Edit(ctx, it.ShortID(), core.EditRequest{ParkUntil: ptr("2026-11-26")}); err != nil {
		t.Fatal(err)
	}
	forever, _ := r.core.Add(ctx, core.AddRequest{Title: "Someday"})
	_, _ = r.core.Move(ctx, forever.ShortID(), lifecycle.Parked, "")
	events := r.core.Subscribe(ctx)

	r.clock.Advance(24 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	if got, _ := r.core.Get(ctx, it.ShortID()); got.State != lifecycle.Parked {
		t.Fatalf("back a day early: %s", got.State)
	}
	r.clock.Advance(16 * time.Hour) // 26 Nov 01:00
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving || !got.ParkUntil.IsZero() || got.Breadcrumb != "back from parking (parked until 26 Nov)" {
		t.Fatalf("after its date: %s %v %q", got.State, got.ParkUntil, got.Breadcrumb)
	}
	ev := nextEvent(t, events, core.ItemReturned)
	if ev.ID != it.ID || ev.From != lifecycle.Parked || ev.Item.State != lifecycle.Moving {
		t.Fatalf("event = %+v", ev)
	}
	if got, _ := r.core.Get(ctx, forever.ShortID()); got.State != lifecycle.Parked {
		t.Fatalf("a task parked with no date came back: %s", got.State)
	}
	// It came back fresh, so it isn't swept straight back out of Doing.
	r.clock.Advance(time.Hour)
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatalf("swept on return: %v", moved)
	}
}

func TestAReturningTaskKeepsAHumanBreadcrumb(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Card valuation"})
	_, _ = r.core.Move(ctx, it.ShortID(), lifecycle.Parked, "")
	_, _ = r.core.Edit(ctx, it.ShortID(), core.EditRequest{ParkUntil: ptr("2026-11-25"), Breadcrumb: ptr("ask Sam about prices")})
	r.clock.Advance(24 * time.Hour)
	_, _ = r.core.Sweep(ctx)
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving || got.Breadcrumb != "ask Sam about prices" {
		t.Fatalf("got %s %q", got.State, got.Breadcrumb)
	}
}
