package index_test

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/clock"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

var seq byte

func mk(t *testing.T, typ item.Type, title, body string, mutate func(*item.Item)) item.Item {
	t.Helper()
	seq++
	it, err := item.New(clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)), bytes.NewReader(bytes.Repeat([]byte{seq}, 16)), typ, title)
	if err != nil {
		t.Fatal(err)
	}
	it.Body = body
	if mutate != nil {
		mutate(&it)
	}
	return it
}

func openIdx(t *testing.T) *index.Index {
	t.Helper()
	ix, err := index.Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	return ix
}

func ids(items ...item.Item) []ulid.ULID {
	out := make([]ulid.ULID, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func equal(a, b []ulid.ULID) bool {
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

func TestSearchFindsTitlesBodiesAndTags(t *testing.T) {
	ix := openIdx(t)
	a := mk(t, item.Task, "Price tracker spike", "", nil)
	b := mk(t, item.Note, "Idea", "a tracker for ferry prices", nil)
	c := mk(t, item.Task, "Unrelated", "", func(it *item.Item) { it.Tags = []string{"tracker"} })
	d := mk(t, item.Task, "Nothing here", "", nil)
	if err := ix.Rebuild(t.Context(), []item.Item{a, b, c, d}); err != nil {
		t.Fatal(err)
	}

	got, err := ix.Search(t.Context(), index.Query{Text: "tracker"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != a.ID {
		t.Fatalf("got %v, want title match %v first of 3", got, a.ID)
	}
}

func TestSearchMatchesWordPrefixes(t *testing.T) {
	ix := openIdx(t)
	a := mk(t, item.Task, "Refactor the scheduler", "", nil)
	_ = ix.Upsert(t.Context(), a)
	got, _ := ix.Search(t.Context(), index.Query{Text: "sched"})
	if !equal(got, ids(a)) {
		t.Fatalf("got %v", got)
	}
}

func TestSearchTreatsPunctuationAsText(t *testing.T) {
	ix := openIdx(t)
	a := mk(t, item.Task, `Fix "quotes" AND parens (now)`, "", nil)
	_ = ix.Upsert(t.Context(), a)
	for _, q := range []string{`"quotes"`, "(now", "AND", "-", `"`, "*"} {
		if _, err := ix.Search(t.Context(), index.Query{Text: q}); err != nil {
			t.Errorf("query %q: %v", q, err)
		}
	}
}

func TestFilters(t *testing.T) {
	ix := openIdx(t)
	work := mk(t, item.Task, "deploy work", "", func(it *item.Item) {
		it.Spaces = []string{"work"}
		it.State = lifecycle.Moving
		it.Links = map[string]string{"repo": "gantry-ops"}
	})
	home := mk(t, item.Task, "deploy home", "", func(it *item.Item) { it.Spaces = []string{"personal"} })
	note := mk(t, item.Note, "deploy note", "", func(it *item.Item) { it.Spaces = []string{"work"} })
	_ = ix.Rebuild(t.Context(), []item.Item{work, home, note})

	cases := []struct {
		name string
		q    index.Query
		want []ulid.ULID
	}{
		{"space", index.Query{Text: "deploy", Space: "work"}, ids(work, note)},
		{"type", index.Query{Text: "deploy", Type: item.Note}, ids(note)},
		{"state", index.Query{Text: "deploy", States: []lifecycle.State{lifecycle.Moving}}, ids(work)},
		{"repo", index.Query{Text: "deploy", Repo: "gantry-ops"}, ids(work)},
		{"no text lists by filter", index.Query{Space: "personal"}, ids(home)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ix.Search(t.Context(), tc.q)
			if err != nil {
				t.Fatal(err)
			}
			if !equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUpsertReplacesAndDeleteRemoves(t *testing.T) {
	ix := openIdx(t)
	a := mk(t, item.Task, "alpha", "", nil)
	_ = ix.Upsert(t.Context(), a)
	a.Title = "beta"
	_ = ix.Upsert(t.Context(), a)
	if got, _ := ix.Search(t.Context(), index.Query{Text: "alpha"}); len(got) != 0 {
		t.Fatalf("stale title still indexed: %v", got)
	}
	if got, _ := ix.Search(t.Context(), index.Query{Text: "beta"}); len(got) != 1 {
		t.Fatalf("new title not indexed: %v", got)
	}
	_ = ix.Delete(t.Context(), a.ID)
	if got, _ := ix.Search(t.Context(), index.Query{Text: "beta"}); len(got) != 0 {
		t.Fatalf("deleted item still indexed: %v", got)
	}
}

func TestRebuildDropsEverythingElse(t *testing.T) {
	ix := openIdx(t)
	_ = ix.Upsert(t.Context(), mk(t, item.Task, "old", "", nil))
	b := mk(t, item.Task, "new", "", nil)
	_ = ix.Rebuild(t.Context(), []item.Item{b})
	got, _ := ix.Search(t.Context(), index.Query{})
	if !equal(got, ids(b)) {
		t.Fatalf("got %v", got)
	}
}

func TestLimit(t *testing.T) {
	ix := openIdx(t)
	_ = ix.Rebuild(t.Context(), []item.Item{mk(t, item.Task, "one", "", nil), mk(t, item.Task, "two", "", nil)})
	if got, _ := ix.Search(t.Context(), index.Query{Limit: 1}); len(got) != 1 {
		t.Fatalf("got %d results, want 1", len(got))
	}
}

func TestReopenKeepsTheIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	ix, _ := index.Open(path)
	a := mk(t, item.Task, "kept", "", nil)
	_ = ix.Upsert(t.Context(), a)
	_ = ix.Close()
	ix, err := index.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close() //nolint:errcheck // test
	if got, _ := ix.Search(t.Context(), index.Query{Text: "kept"}); !equal(got, ids(a)) {
		t.Fatalf("got %v", got)
	}
}
