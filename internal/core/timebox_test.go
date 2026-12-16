package core_test

import (
	"errors"
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

func boxRig(t *testing.T, saves bool) rig {
	t.Helper()
	return newRigWith(t, func(o *core.Options) { o.Timebox = true; o.FileSave = saves })
}

func TestTimeboxIsOffUntilSwitchedOn(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "x"})
	var off *core.ModuleOffError
	if _, err := r.core.StartTimebox(t.Context(), it.ShortID(), time.Hour); !errors.As(err, &off) || off.Key != "timebox" {
		t.Fatalf("got %v", err)
	}
}

func TestTimeboxRunsPausesExtendsAndHoldsNudges(t *testing.T) {
	r := boxRig(t, false)
	ctx := t.Context()
	coldTask(t, r, "Cold one", 20*day) // something that would nudge
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API"})

	if _, err := r.core.StartTimebox(ctx, it.ShortID(), 0); err == nil {
		t.Fatal("started a box with no length")
	}
	box, err := r.core.StartTimebox(ctx, it.ShortID(), 25*time.Minute)
	if err != nil || !box.Running() || box.Budget != 25*time.Minute {
		t.Fatalf("start = %+v %v", box, err)
	}
	got, _ := r.core.Get(ctx, it.ShortID())
	if got.State != lifecycle.Moving || time.Duration(got.Timebox) != 25*time.Minute {
		t.Fatalf("task = %s %v", got.State, got.Timebox)
	}
	other, _ := r.core.Add(ctx, core.AddRequest{Title: "Other"})
	if _, err := r.core.StartTimebox(ctx, other.ShortID(), time.Hour); err == nil {
		t.Fatal("two boxes running at once")
	}
	if _, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatal("nudged while a box runs")
	}

	r.clock.Advance(10 * time.Minute)
	box, _ = r.core.PauseTimebox(ctx, it.ShortID())
	if box.Running() || box.Remaining(r.clock.Now()) != 15*time.Minute {
		t.Fatalf("paused = %+v", box)
	}
	if _, ok, _ := r.core.Nudge(ctx, ""); !ok {
		t.Fatal("a paused box still held nudges")
	}
	r.clock.Advance(time.Hour)
	_, _ = r.core.ResumeTimebox(ctx, it.ShortID())
	box, _ = r.core.ExtendTimebox(ctx, it.ShortID(), 5*time.Minute)
	if box.Remaining(r.clock.Now()) != 20*time.Minute {
		t.Fatalf("extended = %v", box.Remaining(r.clock.Now()))
	}
	boxes, _ := r.core.Timeboxes(ctx)
	if len(boxes) != 1 || boxes[0].ID != it.ID.String() {
		t.Fatalf("boxes = %+v", boxes)
	}

	r.clock.Advance(20 * time.Minute)
	n, ok, _ := r.core.Nudge(ctx, "")
	if !ok || n.Kind != nudge.TimesUp || n.Item.ID != it.ID {
		t.Fatalf("time's up = %+v %v", n, ok)
	}
	// Keep: another box of the same length.
	if _, err := r.core.AnswerNudge(ctx, it.ShortID(), core.Answer{Answer: nudge.Keep}); err != nil {
		t.Fatal(err)
	}
	boxes, _ = r.core.Timeboxes(ctx)
	if len(boxes) != 1 || !boxes[0].Running() || boxes[0].Remaining(r.clock.Now()) != 30*time.Minute {
		t.Fatalf("after keep = %+v", boxes)
	}
	if err := r.core.CancelTimebox(ctx, it.ShortID()); err != nil {
		t.Fatal(err)
	}
	if boxes, _ := r.core.Timeboxes(ctx); len(boxes) != 0 {
		t.Fatalf("after cancel = %+v", boxes)
	}
}

func TestTimesUpParkAndStop(t *testing.T) {
	r := boxRig(t, false)
	ctx := t.Context()
	a, _ := r.core.Add(ctx, core.AddRequest{Title: "A"})
	_, _ = r.core.StartTimebox(ctx, a.ShortID(), time.Minute)
	r.clock.Advance(time.Minute)
	it, err := r.core.AnswerNudge(ctx, a.ShortID(), core.Answer{Answer: nudge.Park})
	if err != nil || it.State != lifecycle.Parked {
		t.Fatalf("park = %v %v", it.State, err)
	}
	b, _ := r.core.Add(ctx, core.AddRequest{Title: "B"})
	_, _ = r.core.StartTimebox(ctx, b.ShortID(), time.Minute)
	r.clock.Advance(time.Minute)
	it, err = r.core.AnswerNudge(ctx, b.ShortID(), core.Answer{Answer: nudge.Stop})
	if err != nil || it.State != lifecycle.Moving {
		t.Fatalf("stop = %v %v", it.State, err)
	}
	if boxes, _ := r.core.Timeboxes(ctx); len(boxes) != 0 {
		t.Fatalf("boxes left = %+v", boxes)
	}
	counts, _ := r.core.NudgeCounts(ctx)
	if counts["times_up/park"] != 1 || counts["times_up/stop"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestTimesUpLandsAfterTheNextSave(t *testing.T) {
	r := boxRig(t, true)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API"})
	_, _ = r.core.StartTimebox(ctx, it.ShortID(), time.Minute)
	r.clock.Advance(90 * time.Second)
	if _, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatal("landed before a save")
	}
	_, _ = r.core.Record(ctx, contract.Event{Kind: contract.EventSave, Repo: "/code/x", Path: "/code/x/a.go", Time: r.clock.Now()})
	if n, ok, _ := r.core.Nudge(ctx, ""); !ok || n.Kind != nudge.TimesUp {
		t.Fatalf("after the save = %+v %v", n, ok)
	}
}

func TestResumingABoxWaitsForTheRunningOne(t *testing.T) {
	r := boxRig(t, false)
	ctx := t.Context()
	a, _ := r.core.Add(ctx, core.AddRequest{Title: "First"})
	b, _ := r.core.Add(ctx, core.AddRequest{Title: "Second"})
	if _, err := r.core.StartTimebox(ctx, a.ShortID(), 25*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.PauseTimebox(ctx, a.ShortID()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.StartTimebox(ctx, b.ShortID(), 25*time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.ResumeTimebox(ctx, a.ShortID()); err == nil {
		t.Fatal("resumed a box while another one runs")
	}
	if err := r.core.CancelTimebox(ctx, b.ShortID()); err != nil {
		t.Fatal(err)
	}
	if box, err := r.core.ResumeTimebox(ctx, a.ShortID()); err != nil || !box.Running() {
		t.Fatalf("resume after the other stopped = %+v %v", box, err)
	}
}
