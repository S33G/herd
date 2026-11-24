package board_test

import (
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/board"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func task(title string, st lifecycle.State, ago time.Duration, mutate ...func(*item.Item)) board.Entry {
	it := item.Item{ID: ulid.Make(), Type: item.Task, Title: title, State: st}
	for _, m := range mutate {
		m(&it)
	}
	return board.Entry{Item: it, LastActivity: t0.Add(-ago)}
}

func pinned(it *item.Item) { it.Pinned = true }
func inWork(it *item.Item) { it.Spaces = []string{"work"} }
func titles(es []board.Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Item.Title
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTodayShowsAtMostThreePinnedThenNeedsYouThenRecentlyMoving(t *testing.T) {
	entries := []board.Entry{
		task("old moving", lifecycle.Moving, 5*time.Hour),
		task("fresh moving", lifecycle.Moving, time.Minute),
		task("waiting on me", lifecycle.NeedsYou, 2*24*time.Hour),
		task("pinned plan", lifecycle.Planned, 9*24*time.Hour, pinned),
		task("pinned but done", lifecycle.Done, time.Hour, pinned),
		task("captured", lifecycle.Captured, 0),
	}
	got := titles(board.Today(entries, ""))
	want := []string{"pinned plan", "waiting on me", "fresh moving"}
	if !eq(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTodayRespectsTheSpace(t *testing.T) {
	entries := []board.Entry{
		task("home thing", lifecycle.Moving, time.Minute),
		task("work thing", lifecycle.Moving, time.Hour, inWork),
	}
	if got := titles(board.Today(entries, "work")); !eq(got, []string{"work thing"}) {
		t.Fatalf("got %v", got)
	}
}

func TestColumnsPutGoingColdInTodoAndHideParkedUnlessAsked(t *testing.T) {
	entries := []board.Entry{
		task("a", lifecycle.Captured, 3*time.Hour),
		task("b", lifecycle.GoingCold, 2*time.Hour),
		task("c", lifecycle.Parked, time.Hour),
		task("d", lifecycle.Moving, 0),
		task("e", lifecycle.Done, 0),
		{Item: item.Item{ID: ulid.Make(), Type: item.Note, Title: "a note"}},
	}
	cols := board.Columns(entries, board.View{})
	if got := titles(cols[lifecycle.Todo]); !eq(got, []string{"b", "a"}) {
		t.Errorf("todo = %v (most recent first, parked hidden)", got)
	}
	if got := titles(cols[lifecycle.Doing]); !eq(got, []string{"d"}) {
		t.Errorf("doing = %v", got)
	}
	if got := titles(cols[lifecycle.DoneColumn]); !eq(got, []string{"e"}) {
		t.Errorf("done = %v", got)
	}
	cols = board.Columns(entries, board.View{ShowParked: true})
	if got := titles(cols[lifecycle.Todo]); !eq(got, []string{"c", "b", "a"}) {
		t.Errorf("todo with parked = %v", got)
	}
}
