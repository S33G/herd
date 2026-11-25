package item_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// canonical is a task written exactly as Marshal writes it, so it must
// round-trip byte for byte.
const canonical = `---
id: 01JFZ6Q8X4M2N7P3R5T7V9W1Y3
type: task
title: Gantry ops API skeleton
state: moving # set by the board
spaces: [work]
parent: ~/work/gantry-ops
links:
  repo: git@example.com:me/gantry-ops.git
  branch: feature/ops-api
  worktree: ~/work/gantry-ops-wt/ops-api
origin: manual
author: you
created: 2026-12-14T09:12:00Z
updated: 2026-12-14T16:40:00Z
breadcrumb: 'next: run tests'
doing_timeout: 3d
timebox: 45m
tags: [api]
estimate: 5
custom:
  nested: [1, 2]
---

## Plan

- [x] Router and health check
- [ ] Run tests
`

func mustParse(t *testing.T, s string) item.Item {
	t.Helper()
	it, err := item.Parse([]byte(s))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return it
}

func mustMarshal(t *testing.T, it item.Item) string {
	t.Helper()
	b, err := item.Marshal(it)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(b)
}

func TestParseReadsKnownFields(t *testing.T) {
	it := mustParse(t, canonical)

	checks := []struct{ name, got, want string }{
		{"id", it.ID.String(), "01JFZ6Q8X4M2N7P3R5T7V9W1Y3"},
		{"type", string(it.Type), "task"},
		{"title", it.Title, "Gantry ops API skeleton"},
		{"state", string(it.State), "moving"},
		{"parent", it.Parent, "~/work/gantry-ops"},
		{"repo", it.Links["repo"], "git@example.com:me/gantry-ops.git"},
		{"branch", it.Links["branch"], "feature/ops-api"},
		{"origin", string(it.Origin), "manual"},
		{"author", it.Author, "you"},
		{"breadcrumb", it.Breadcrumb, "next: run tests"},
		{"created", it.Created.Format(time.RFC3339), "2026-12-14T09:12:00Z"},
		{"doing_timeout", it.DoingTimeout.String(), "3d"},
		{"timebox", it.Timebox.String(), "45m"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if len(it.Spaces) != 1 || it.Spaces[0] != "work" {
		t.Errorf("spaces = %v", it.Spaces)
	}
	if !strings.HasPrefix(it.Body, "\n## Plan") {
		t.Errorf("body = %q", it.Body)
	}
}

func TestCanonicalFileRoundTripsByteForByte(t *testing.T) {
	if got := mustMarshal(t, mustParse(t, canonical)); got != canonical {
		t.Fatalf("round trip changed the file:\n--- got ---\n%s\n--- want ---\n%s", got, canonical)
	}
}

func TestUnknownFieldsAreKeptInOrder(t *testing.T) {
	it := mustParse(t, canonical)

	if got := strings.Join(it.ExtraKeys(), ","); got != "estimate,custom" {
		t.Fatalf("ExtraKeys = %q", got)
	}
	out := mustMarshal(t, it)
	if !strings.Contains(out, "estimate: 5\ncustom:\n  nested: [1, 2]\n") {
		t.Fatalf("unknown fields lost or reordered:\n%s", out)
	}
}

func TestCommentSurvivesAValueChange(t *testing.T) {
	it := mustParse(t, canonical)
	it.State = lifecycle.GoingCold

	out := mustMarshal(t, it)
	if !strings.Contains(out, "state: going_cold # set by the board\n") {
		t.Fatalf("comment lost:\n%s", out)
	}
}

func TestStringsThatLookLikeOtherTypesStayStrings(t *testing.T) {
	it := mustParse(t, canonical)
	it.Title = "yes"
	it.Breadcrumb = "123"
	it.Author = "null"
	it.Tags = []string{"on", "1.5", "- dash", "#hash"}

	again := mustParse(t, mustMarshal(t, it))
	if again.Title != "yes" || again.Breadcrumb != "123" || again.Author != "null" {
		t.Fatalf("scalars changed: title=%q breadcrumb=%q author=%q", again.Title, again.Breadcrumb, again.Author)
	}
	if strings.Join(again.Tags, "|") != "on|1.5|- dash|#hash" {
		t.Fatalf("tags changed: %q", again.Tags)
	}
}

func TestBodyIsKeptExactly(t *testing.T) {
	bodies := []string{
		"",
		"no trailing newline",
		"\n---\nnot front matter\n---\n",
		"trailing spaces   \n\n\n",
	}
	for _, body := range bodies {
		it := mustParse(t, canonical)
		it.Body = body
		if got := mustParse(t, mustMarshal(t, it)).Body; got != body {
			t.Errorf("body %q came back as %q", body, got)
		}
	}
}

func TestParseAcceptsWindowsLineEndings(t *testing.T) {
	crlf := strings.ReplaceAll(canonical, "\n", "\r\n")
	it := mustParse(t, crlf)
	if it.Title != "Gantry ops API skeleton" {
		t.Fatalf("title = %q", it.Title)
	}
	if strings.Contains(it.Body, "\r") {
		t.Fatalf("body kept CR characters: %q", it.Body)
	}
}

func TestMinimalNoteRoundTrips(t *testing.T) {
	const note = "---\nid: 01JFZ6Q8X4M2N7P3R5T7V9W1Y4\ntype: note\n---\nremember the milk\n"
	it := mustParse(t, note)
	if it.Type != item.Note || it.State != "" {
		t.Fatalf("type=%q state=%q", it.Type, it.State)
	}
	if got := mustMarshal(t, it); got != note {
		t.Fatalf("got %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	tests := map[string]string{
		"no front matter":     "just text\n",
		"unterminated":        "---\ntitle: x\n",
		"not a mapping":       "---\n- a\n- b\n---\n",
		"duplicate key":       "---\ntitle: a\ntitle: b\n---\n",
		"bad id":              "---\nid: not-a-ulid\n---\n",
		"bad time":            "---\ncreated: yesterday\n---\n",
		"bad duration":        "---\ndoing_timeout: soon\n---\n",
		"spaces not a list":   "---\nspaces: work\n---\n",
		"links not a mapping": "---\nlinks: [a]\n---\n",
		"private not a bool":  "---\nprivate: maybe\n---\n",
		"bad yaml":            "---\ntitle: [unclosed\n---\n",
		"bad park date":       "---\npark_until: next week\n---\n",
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := item.Parse([]byte(in)); err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
		})
	}
}

func TestNewTask(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	it, err := item.New(clock.NewFake(now), bytes.NewReader(make([]byte, 64)), item.Task, "Price tracker spike")
	if err != nil {
		t.Fatal(err)
	}

	if got := time.UnixMilli(int64(it.ID.Time())).UTC(); !got.Equal(now) {
		t.Errorf("id time = %v, want %v", got, now)
	}
	if !it.Created.Equal(now) || !it.Updated.Equal(now) {
		t.Errorf("created=%v updated=%v", it.Created, it.Updated)
	}
	if it.State != lifecycle.Captured || it.Origin != item.Manual || it.Author != "you" {
		t.Errorf("state=%q origin=%q author=%q", it.State, it.Origin, it.Author)
	}
	if err := it.Validate(); err != nil {
		t.Errorf("new task is invalid: %v", err)
	}
}

func TestNewNoteHasNoState(t *testing.T) {
	it, err := item.New(clock.NewFake(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)), bytes.NewReader(make([]byte, 64)), item.Note, "")
	if err != nil {
		t.Fatal(err)
	}
	if it.State != "" {
		t.Fatalf("note state = %q", it.State)
	}
	if err := it.Validate(); err != nil {
		t.Fatalf("new note is invalid: %v", err)
	}
}

func TestValidate(t *testing.T) {
	base := func() item.Item {
		it := mustParse(t, canonical)
		return it
	}
	tests := []struct {
		name  string
		edit  func(*item.Item)
		valid bool
	}{
		{"canonical", func(*item.Item) {}, true},
		{"missing id", func(i *item.Item) { i.ID = item.Item{}.ID }, false},
		{"unknown type", func(i *item.Item) { i.Type = "epic" }, false},
		{"task without state", func(i *item.Item) { i.State = "" }, false},
		{"task with unknown state", func(i *item.Item) { i.State = "overdue" }, false},
		{"note with state", func(i *item.Item) { i.Type = item.Note }, false},
		{"unknown origin", func(i *item.Item) { i.Origin = "magic" }, false},
		{"park date when not parked", func(i *item.Item) { i.ParkUntil = time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC) }, false},
		{"parked with date", func(i *item.Item) {
			i.State = lifecycle.Parked
			i.ParkUntil = time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
		}, true},
		{"updated before created", func(i *item.Item) { i.Updated = i.Created.Add(-time.Hour) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it := base()
			tt.edit(&it)
			if err := it.Validate(); (err == nil) != tt.valid {
				t.Fatalf("Validate() = %v, want valid=%v", err, tt.valid)
			}
		})
	}
}

func TestFileName(t *testing.T) {
	it := mustParse(t, canonical)
	tests := map[string]string{
		"Gantry ops API skeleton":        "gantry-ops-api-skeleton--w1y3.md",
		"Pokémon card valuation idea!":   "pokémon-card-valuation-idea--w1y3.md",
		"  ../../etc/passwd  ":           "etc-passwd--w1y3.md",
		"":                               "untitled--w1y3.md",
		strings.Repeat("long word ", 20): strings.TrimSuffix(strings.Repeat("long-word-", 6), "-") + "--w1y3.md",
	}
	for title, want := range tests {
		it.Title = title
		if got := it.FileName(); got != want {
			t.Errorf("FileName(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestIsPlan(t *testing.T) {
	it := mustParse(t, canonical)
	if !it.IsPlan() {
		t.Error("task with a ## Plan section should be a plan")
	}
	it.Body = "just notes"
	if it.IsPlan() {
		t.Error("task with no plan section should not be a plan")
	}
	it.PlanSource = "~/.claude/plans/x.md"
	if !it.IsPlan() {
		t.Error("task with a plan_source should be a plan")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(canonical)
	f.Add("---\nid: 01JFZ6Q8X4M2N7P3R5T7V9W1Y4\ntype: note\n---\nbody\n")
	f.Add("---\ntitle: 'yes'\ntags: [a, b]\nx: {y: z}\n---\n")
	f.Add("---\n# just a comment\n---\n")

	f.Fuzz(func(t *testing.T, in string) {
		it, err := item.Parse([]byte(in))
		if err != nil {
			return
		}
		out, err := item.Marshal(it)
		if err != nil {
			t.Fatalf("Marshal of a parsed item failed: %v", err)
		}
		again, err := item.Parse(out)
		if err != nil {
			t.Fatalf("Parse of Marshal output failed: %v\n%s", err, out)
		}
		out2, err := item.Marshal(again)
		if err != nil {
			t.Fatalf("second Marshal failed: %v", err)
		}
		if !bytes.Equal(out, out2) {
			t.Fatalf("not stable after one round trip:\n--- first ---\n%s\n--- second ---\n%s", out, out2)
		}
	})
}

func TestCloneSharesNothingMutable(t *testing.T) {
	raw := "---\nid: 01JF0000000000000000000000\ntype: task\ntitle: x\nstate: captured\nspaces: [work]\nlinks:\n  repo: r\ntags: [a]\ncustom: kept # note\n---\n"
	orig, err := item.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := orig.Clone()
	c.Spaces[0], c.Tags[0], c.Links["repo"] = "home", "b", "other"
	if orig.Spaces[0] != "work" || orig.Tags[0] != "a" || orig.Links["repo"] != "r" {
		t.Fatalf("clone shares state with the original: %+v", orig)
	}
	out, _ := item.Marshal(c)
	if !strings.Contains(string(out), "custom: kept # note") {
		t.Fatalf("clone lost unknown fields:\n%s", out)
	}
}
