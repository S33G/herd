package nudge_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/board"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/nudge"
)

// A Tuesday morning.
var now = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

func task(title string, st lifecycle.State, quiet time.Duration, mutate ...func(*item.Item)) board.Entry {
	it := item.Item{ID: ulid.Make(), Type: item.Task, Title: title, State: st, Updated: now.Add(-quiet)}
	for _, m := range mutate {
		m(&it)
	}
	return board.Entry{Item: it, LastActivity: now.Add(-quiet)}
}

func inWork(it *item.Item) { it.Spaces = []string{"work"} }

var rules = nudge.Rules{ColdAfter: 14 * day}

func next(t *testing.T, es []board.Entry, space string, at time.Time, r nudge.Rules, marks map[string]nudge.Mark) (nudge.Nudge, bool) {
	t.Helper()
	return nudge.Next(es, space, at, r, marks)
}

func TestNeedsYouComesFirstOldestFirstThenColdQuietLongest(t *testing.T) {
	es := []board.Entry{
		task("cold a while", lifecycle.GoingCold, 20*day),
		task("cold for ages", lifecycle.GoingCold, 40*day),
		task("cold, not long enough", lifecycle.GoingCold, 5*day),
		task("waiting since monday", lifecycle.NeedsYou, day),
		task("waiting since last week", lifecycle.NeedsYou, 6*day),
		task("parked", lifecycle.Parked, 90*day),
		task("done", lifecycle.Done, 90*day),
		task("dropped", lifecycle.Dropped, 90*day),
		task("moving", lifecycle.Moving, 30*day),
	}
	marks := map[string]nudge.Mark{}
	var order []string
	for {
		n, ok := next(t, es, "", now, rules, marks)
		if !ok {
			break
		}
		order = append(order, n.Item.Title)
		marks[n.Item.ID.String()] = nudge.Mark{DismissedAt: now}
	}
	want := "waiting since last week, waiting since monday, cold for ages, cold a while"
	if got := strings.Join(order, ", "); got != want {
		t.Fatalf("order = %s\nwant    %s", got, want)
	}
}

func TestEachKindOffersItsAnswers(t *testing.T) {
	n, _ := next(t, []board.Entry{task("cold", lifecycle.GoingCold, 20*day)}, "", now, rules, nil)
	if n.Kind != nudge.GoingCold || strings.Join(n.Answers, " ") != "keep park drop snooze later" || !strings.Contains(n.Question, "cold") {
		t.Fatalf("cold nudge = %+v", n)
	}
	if n.Quiet != 20*day {
		t.Fatalf("quiet = %v", n.Quiet)
	}
	n, _ = next(t, []board.Entry{task("review", lifecycle.NeedsYou, day)}, "", now, rules, nil)
	if n.Kind != nudge.NeedsYou || strings.Join(n.Answers, " ") != "keep snooze later" {
		t.Fatalf("needs-you nudge = %+v", n)
	}
}

func TestSnoozeAndLater(t *testing.T) {
	e := task("cold", lifecycle.GoingCold, 20*day)
	id := e.Item.ID.String()
	es := []board.Entry{e}
	if _, ok := next(t, es, "", now, rules, map[string]nudge.Mark{id: {SnoozedUntil: now.Add(day)}}); ok {
		t.Fatal("snoozed item nudged")
	}
	if _, ok := next(t, es, "", now.Add(day), rules, map[string]nudge.Mark{id: {SnoozedUntil: now.Add(day)}}); !ok {
		t.Fatal("snooze never ended")
	}
	// "Later" means nothing more until something happens on the item.
	later := map[string]nudge.Mark{id: {DismissedAt: now}}
	if _, ok := next(t, es, "", now.Add(30*day), rules, later); ok {
		t.Fatal("dismissed nudge came back with no new activity")
	}
	e.LastActivity = now.Add(time.Hour)
	if _, ok := next(t, []board.Entry{e}, "", now.Add(30*day), rules, later); !ok {
		t.Fatal("new activity didn't re-arm the nudge")
	}
}

func TestQuietHoursAndSpaces(t *testing.T) {
	work := task("work thing", lifecycle.NeedsYou, day, inWork)
	home := task("home thing", lifecycle.NeedsYou, 2*day)
	es := []board.Entry{work, home}

	r := rules
	r.QuietHours = "18:00-08:30"
	if _, ok := next(t, es, "", time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC), r, nil); ok {
		t.Fatal("nudged in quiet hours")
	}
	if _, ok := next(t, es, "", time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC), r, nil); ok {
		t.Fatal("nudged in quiet hours after midnight")
	}
	if _, ok := next(t, es, "", now, r, nil); !ok {
		t.Fatal("no nudge in working hours")
	}

	// Only the current space nudges.
	if n, ok := next(t, es, "work", now, rules, nil); !ok || n.Item.Title != "work thing" {
		t.Fatalf("space nudge = %+v %v", n, ok)
	}

	// No work nudges at weekends.
	r = rules
	r.SpaceQuietHours = map[string]string{"work": "weekends"}
	saturday := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	if n, ok := next(t, []board.Entry{work}, "", saturday, r, nil); ok {
		t.Fatalf("work nudge at the weekend: %+v", n)
	}
	if _, ok := next(t, []board.Entry{work}, "", now, r, nil); !ok {
		t.Fatal("work nudge missing on a weekday")
	}
}

func TestParseQuiet(t *testing.T) {
	for _, bad := range []string{"6pm-8am", "18:00", "25:00-08:00", "weekdays"} {
		if err := nudge.CheckQuiet(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"", "18:00-08:30", "weekends", "12:00-13:00"} {
		if err := nudge.CheckQuiet(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestDigestIsThreeCalmLines(t *testing.T) {
	es := []board.Entry{
		task("Ship the scraper", lifecycle.Done, 2*time.Hour),
		task("Old win", lifecycle.Done, 20*day),
		task("Review Ana's MR", lifecycle.NeedsYou, 3*day),
		task("Ops API", lifecycle.GoingCold, 9*day),
	}
	d := nudge.Digest(es, "", now)
	if !strings.Contains(d.Win, "Ship the scraper") || !strings.Contains(d.Waiting, "Review Ana's MR") || !strings.Contains(d.Cold, "Ops API") {
		t.Fatalf("digest = %+v", d)
	}
	empty := nudge.Digest(nil, "", now)
	if empty.Win == "" || empty.Waiting == "" || empty.Cold == "" {
		t.Fatalf("empty digest has blank lines: %+v", empty)
	}
	if lines := d.Lines(); len(lines) != 3 {
		t.Fatalf("lines = %v", lines)
	}
}
