package nudge_test

import (
	"strings"
	"testing"
	"time"

	"herd/internal/board"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

func TestARunningBoxHoldsOtherNudges(t *testing.T) {
	boxed := task("Ops API", lifecycle.Moving, 0)
	waiting := task("Review", lifecycle.NeedsYou, day)
	es := []board.Entry{boxed, waiting}
	live := nudge.Live{Boxes: []nudge.Box{{Item: boxed.Item, EndsAt: now.Add(10 * time.Minute)}}}
	if n, ok := nudge.NextWith(es, "", now, rules, nil, live); ok {
		t.Fatalf("nudged during a box: %+v", n)
	}
	// A paused box doesn't hold anything.
	live.Boxes[0].Paused = true
	if n, ok := nudge.NextWith(es, "", now, rules, nil, live); !ok || n.Item.Title != "Review" {
		t.Fatalf("paused box: %+v %v", n, ok)
	}
}

func TestTimesUpComesFirstAndWaitsForASave(t *testing.T) {
	boxed := task("Ops API", lifecycle.Moving, 0)
	es := []board.Entry{boxed, task("Review", lifecycle.NeedsYou, day)}
	ended := now.Add(-time.Minute)
	live := nudge.Live{Boxes: []nudge.Box{{Item: boxed.Item, EndsAt: ended}}}

	n, ok := nudge.NextWith(es, "", now, rules, nil, live)
	if !ok || n.Kind != nudge.TimesUp || n.Item.Title != "Ops API" || strings.Join(n.Answers, " ") != "keep park stop" {
		t.Fatalf("time's up = %+v %v", n, ok)
	}

	// With file saves on, the prompt waits for the next save...
	live.SavesOn, live.Grace = true, 2*time.Minute
	live.LastSave = ended.Add(-time.Second)
	if n, ok := nudge.NextWith(es, "", now, rules, nil, live); ok {
		t.Fatalf("landed before a save: %+v", n)
	}
	// ...and lands once one comes,
	live.LastSave = now
	if n, ok := nudge.NextWith(es, "", now, rules, nil, live); !ok || n.Kind != nudge.TimesUp {
		t.Fatalf("after a save: %+v %v", n, ok)
	}
	// or once the grace period is over.
	live.LastSave = ended.Add(-time.Second)
	if n, ok := nudge.NextWith(es, "", ended.Add(2*time.Minute), rules, nil, live); !ok || n.Kind != nudge.TimesUp {
		t.Fatalf("after grace: %+v %v", n, ok)
	}

	// Its own end prompt shows even in quiet hours.
	r := rules
	r.QuietHours = "00:00-23:59"
	if n, ok := nudge.NextWith(es, "", now, r, nil, nudge.Live{Boxes: live.Boxes}); !ok || n.Kind != nudge.TimesUp {
		t.Fatalf("quiet hours: %+v %v", n, ok)
	}
}
