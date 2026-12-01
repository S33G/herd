package core_test

import (
	"errors"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

const day = 24 * time.Hour

// coldTask adds a task, gets it moving, then lets it go cold and quiet.
func coldTask(t *testing.T, r rig, title string, quiet time.Duration) string {
	t.Helper()
	ctx := t.Context()
	it, err := r.core.Add(ctx, core.AddRequest{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Move(ctx, it.ShortID(), lifecycle.Moving, ""); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(quiet)
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	return it.ShortID()
}

func TestNudgeAskAndAnswer(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	if _, ok, err := r.core.Nudge(ctx, ""); err != nil || ok {
		t.Fatalf("nudge with nothing to ask: %v %v", ok, err)
	}
	ref := coldTask(t, r, "Ops API", 20*day)
	events := r.core.Subscribe(ctx)
	n, ok, err := r.core.Nudge(ctx, "")
	if err != nil || !ok || n.Kind != nudge.GoingCold || n.Item.ShortID() != ref {
		t.Fatalf("nudge = %+v %v %v", n, ok, err)
	}

	// Snooze a week: nothing until then.
	if _, err := r.core.AnswerNudge(ctx, ref, core.Answer{Answer: nudge.Snooze, Until: r.clock.Now().Add(7 * day)}); err != nil {
		t.Fatal(err)
	}
	for ev := range events {
		if ev.Kind == core.NudgeChanged {
			break
		}
	}
	if _, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatal("snoozed nudge still asked")
	}
	r.clock.Advance(7 * day)
	if _, ok, _ := r.core.Nudge(ctx, ""); !ok {
		t.Fatal("snooze never ended")
	}

	// Keep moves it back to Moving with its clock restarted.
	it, err := r.core.AnswerNudge(ctx, ref, core.Answer{Answer: nudge.Keep})
	if err != nil || it.State != lifecycle.Moving {
		t.Fatalf("keep = %+v %v", it.State, err)
	}
	if moved, _ := r.core.Sweep(ctx); len(moved) != 0 {
		t.Fatal("kept task swept straight back")
	}
	if _, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatal("kept task still nudged")
	}
	counts, _ := r.core.NudgeCounts(ctx)
	if counts["going_cold/snooze"] != 1 || counts["going_cold/keep"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestNudgeAnswersParkDropAndLater(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	a := coldTask(t, r, "Spike A", 20*day)
	b := coldTask(t, r, "Spike B", 0)
	c := coldTask(t, r, "Spike C", 0)
	r.clock.Advance(20 * day)
	if _, err := r.core.Sweep(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := r.core.AnswerNudge(ctx, a, core.Answer{Answer: nudge.Drop}); err == nil {
		t.Fatal("dropped with no reason")
	}
	if it, err := r.core.AnswerNudge(ctx, a, core.Answer{Answer: nudge.Drop, Reason: "not needed"}); err != nil || it.State != lifecycle.Dropped {
		t.Fatalf("drop = %v %v", it.State, err)
	}
	if it, err := r.core.AnswerNudge(ctx, b, core.Answer{Answer: nudge.Park}); err != nil || it.State != lifecycle.Parked {
		t.Fatalf("park = %v %v", it.State, err)
	}
	if _, err := r.core.AnswerNudge(ctx, c, core.Answer{Answer: nudge.Later}); err != nil {
		t.Fatal(err)
	}
	if n, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatalf("still nudging: %+v", n)
	}
	if _, err := r.core.AnswerNudge(ctx, c, core.Answer{Answer: "shrug"}); !errors.Is(err, core.ErrBadAnswer) {
		t.Fatalf("bad answer: %v", err)
	}
	if _, err := r.core.AnswerNudge(ctx, c, core.Answer{Answer: nudge.Snooze}); !errors.Is(err, core.ErrBadAnswer) {
		t.Fatalf("snooze with no time: %v", err)
	}
}

func TestQuietHoursUseTheConfiguredZone(t *testing.T) {
	zone := time.FixedZone("UTC+10", 10*3600)
	r := newRigWith(t, func(o *core.Options) {
		o.Nudges = nudge.Rules{QuietHours: "18:00-08:30"}
		o.Location = zone
	})
	coldTask(t, r, "Ops API", 20*day)
	// The rig starts at 09:00 UTC; twenty days on it is 19:00 in UTC+10.
	if _, ok, _ := r.core.Nudge(t.Context(), ""); ok {
		t.Fatal("nudged in local quiet hours")
	}
}

func TestDigest(t *testing.T) {
	r := newRig(t)
	coldTask(t, r, "Ops API", 20*day)
	d, err := r.core.Digest(t.Context(), "")
	if err != nil || d.Cold != "Going cold: Ops API, quiet for 20 days." {
		t.Fatalf("digest = %+v %v", d, err)
	}
}

func TestAnnounceDigest(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	coldTask(t, r, "Ops API", 20*day)
	events := r.core.Subscribe(ctx)
	if err := r.core.AnnounceDigest(ctx); err != nil {
		t.Fatal(err)
	}
	for ev := range events {
		if ev.Kind == core.DigestReady {
			if ev.Digest == nil || ev.Digest.Cold != "Going cold: Ops API, quiet for 20 days." {
				t.Fatalf("digest event = %+v", ev.Digest)
			}
			return
		}
	}
}

func TestNudgesWaitWhileASaveIsSettling(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	coldTask(t, r, "Ops API", 20*day)
	r.core.SetEditing(true)
	if _, ok, _ := r.core.Nudge(ctx, ""); ok {
		t.Fatal("nudged mid-save")
	}
	events := r.core.Subscribe(ctx)
	r.core.SetEditing(false)
	for ev := range events {
		if ev.Kind == core.NudgeChanged {
			break
		}
	}
	if _, ok, _ := r.core.Nudge(ctx, ""); !ok {
		t.Fatal("nudge didn't land after the save")
	}
}
