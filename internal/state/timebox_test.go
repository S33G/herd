package state_test

import (
	"testing"
	"time"

	"herd/internal/state"
)

func TestTimeboxes(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	box := state.Timebox{ID: "a", Budget: 25 * time.Minute, Started: t0}
	if err := db.PutTimebox(ctx, box); err != nil {
		t.Fatal(err)
	}
	if got := box.Remaining(t0.Add(10 * time.Minute)); got != 15*time.Minute {
		t.Fatalf("remaining = %v", got)
	}
	if !box.EndsAt().Equal(t0.Add(25 * time.Minute)) {
		t.Fatalf("ends at %v", box.EndsAt())
	}
	// Paused after 10 minutes: the clock stops.
	box = box.Pause(t0.Add(10 * time.Minute))
	if box.Running() || box.Remaining(t0.Add(time.Hour)) != 15*time.Minute {
		t.Fatalf("paused = %+v", box)
	}
	box = box.Resume(t0.Add(time.Hour))
	if got := box.Remaining(t0.Add(time.Hour + 5*time.Minute)); got != 10*time.Minute {
		t.Fatalf("after resume = %v", got)
	}
	_ = db.PutTimebox(ctx, box)
	_ = db.PutTimebox(ctx, state.Timebox{ID: "b", Budget: time.Hour})
	got, err := db.Timeboxes(ctx)
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[0].Used != 10*time.Minute || !got[0].Started.Equal(t0.Add(time.Hour)) || got[1].Running() {
		t.Fatalf("boxes = %+v %v", got, err)
	}
	if err := db.DeleteTimebox(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Timeboxes(ctx); len(got) != 1 {
		t.Fatalf("after delete = %+v", got)
	}
}
