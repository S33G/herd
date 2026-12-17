package core_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

type recordingStore struct {
	contract.Store
	writes []item.Item
}

func (s *recordingStore) Put(ctx context.Context, it item.Item) error {
	s.writes = append(s.writes, it.Clone())
	return s.Store.Put(ctx, it)
}

func TestRecordedTasksAreCompleteOnFirstWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		event  contract.Event
		author string
		state  lifecycle.State
	}{
		{"noticed plan", contract.Event{Kind: contract.EventPlan, Tool: "claude-code", Title: "Ops API", Text: "- [ ] routes"}, "tool:claude-code", lifecycle.Planned},
		{"review", contract.Event{Kind: contract.EventReview, Source: "github", Session: "12", Title: "Review #12"}, "tool:github", lifecycle.NeedsYou},
		{"new branch", branchOn("/code/r", "feat/ops-api"), "tool:herd", lifecycle.Moving},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &recordingStore{}
			r := newRigWith(t, func(o *core.Options) {
				store.Store = o.Store
				o.Store, o.AutoRecord = store, true
			})
			rec, err := r.core.Record(t.Context(), tc.event)
			if err != nil || rec.Item == nil {
				t.Fatalf("record = %+v, %v", rec, err)
			}
			if len(store.writes) != 1 || store.writes[0].Author != tc.author || store.writes[0].State != tc.state || store.writes[0].Origin != item.Auto {
				t.Fatalf("want one write, already auto with author %q and state %q; got %+v", tc.author, tc.state, store.writes)
			}
		})
	}
}

func TestToolsReportPlansAndNotes(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.MCP = true })
	ctx := t.Context()
	plan := contract.Event{Kind: contract.EventPlan, Tool: "Codex", Title: "Ops API", Text: "- [ ] routes", Repo: "/code/r", Branch: "feat/ops"}

	got, err := r.core.Report(ctx, plan)
	if err != nil || !got.Created {
		t.Fatalf("report = %+v, %v", got, err)
	}
	it := got.Item
	if it.Author != "tool:codex" || it.Type != item.Task || !it.IsPlan() || it.State != lifecycle.Planned ||
		it.Links["repo"] != "/code/r" || it.Links["branch"] != "feat/ops" || !strings.Contains(it.Body, "- [ ] routes") {
		t.Fatalf("plan item = %+v", it)
	}

	plan.Text = "- [x] routes\n- [ ] auth"
	again, err := r.core.Report(ctx, plan)
	if err != nil || again.Created || again.Item.ID != it.ID || !strings.Contains(again.Item.Body, "- [ ] auth") {
		t.Fatalf("update by title = %+v, %v", again, err)
	}

	keyed := contract.Event{Kind: contract.EventPlan, Tool: "codex", Session: "s1", Title: "Cache", Text: "x"}
	first, _ := r.core.Report(ctx, keyed)
	keyed.Title = "Cache layer"
	renamed, err := r.core.Report(ctx, keyed)
	if err != nil || renamed.Item.ID != first.Item.ID || renamed.Item.Title != "Cache layer" {
		t.Fatalf("update by key = %+v, %v", renamed, err)
	}

	// A person edits the plan; the tool's next report doesn't overwrite it.
	if _, err := r.core.Update(ctx, it.ShortID(), func(i *item.Item) error { i.Body = "## Plan\n\nmy own words\n"; return nil }); err != nil {
		t.Fatal(err)
	}
	plan.Text = "- [x] routes\n- [x] auth"
	kept, err := r.core.Report(ctx, plan)
	if err != nil || !kept.Kept || kept.Item.Type != item.Note || kept.Item.Parent != it.ID.String() || kept.Item.Author != "tool:codex" ||
		!strings.Contains(kept.Item.Body, "- [x] auth") {
		t.Fatalf("kept = %+v, %v", kept, err)
	}
	if now, _ := r.core.Get(ctx, it.ShortID()); now.Body != "## Plan\n\nmy own words\n" {
		t.Fatalf("the person's edit was overwritten: %q", now.Body)
	}

	// A person's own task with the same title is never touched.
	mine, _ := r.core.Add(ctx, core.AddRequest{Title: "Mine", Body: "## Plan\n\nhuman\n"})
	other, err := r.core.Report(ctx, contract.Event{Kind: contract.EventPlan, Tool: "codex", Title: "Mine", Text: "tool"})
	if err != nil || other.Item.ID == mine.ID || !other.Created {
		t.Fatalf("matched a human task: %+v, %v", other, err)
	}

	note, err := r.core.Report(ctx, contract.Event{Kind: contract.EventItem, Tool: "codex", Text: "Rate limit is 60/min\nper key", ItemID: it.ShortID()})
	if err != nil || note.Item.Type != item.Note || note.Item.Title != "Rate limit is 60/min" || note.Item.Parent != it.ID.String() || note.Item.Author != "tool:codex" {
		t.Fatalf("note = %+v, %v", note, err)
	}
}

func TestReportsNeedATool(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.MCP = true })
	for _, ev := range []contract.Event{
		{Kind: contract.EventPlan, Title: "x", Text: "y"},
		{Kind: contract.EventPlan, Tool: "!!", Title: "x", Text: "y"},
		{Kind: contract.EventPlan, Tool: "codex", Text: "y"},
		{Kind: contract.EventItem, Tool: "codex"},
		{Kind: contract.EventCommit, Tool: "codex", Title: "x"},
	} {
		if _, err := r.core.Report(t.Context(), ev); err == nil {
			t.Errorf("accepted %+v", ev)
		}
	}
}

func TestReportsAreAModule(t *testing.T) {
	r := newRig(t)
	var off *core.ModuleOffError
	if _, err := r.core.Report(t.Context(), contract.Event{Kind: contract.EventPlan, Tool: "codex", Title: "x", Text: "y"}); !errors.As(err, &off) || off.Key != "mcp" {
		t.Fatalf("got %v", err)
	}
}

func TestPlansSeenInAToolAreAutoRecorded(t *testing.T) {
	r := newRig(t) // no MCP needed: the plan was found, not sent
	ctx := t.Context()
	ev := contract.Event{Kind: contract.EventPlan, Tool: "claude-code", Session: "s1", Title: "Ops API", Text: "- [ ] routes", Repo: "/code/r", Time: r.clock.Now()}

	rec, err := r.core.Record(ctx, ev)
	if err != nil || rec.Item == nil || !rec.Auto || rec.Item.Origin != item.Auto || rec.Item.Author != "tool:claude-code" || !rec.Item.IsPlan() {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	ev.Text = "- [x] routes"
	again, err := r.core.Record(ctx, ev)
	if err != nil || again.Item == nil || again.Item.ID != rec.Item.ID || !strings.Contains(again.Item.Body, "[x] routes") {
		t.Fatalf("update = %+v, %v", again, err)
	}
	if auto, _ := r.core.AutoTasks(ctx); len(auto) != 1 {
		t.Fatalf("noticed = %d", len(auto))
	}

	// Dismissed stays dismissed, even as the tool keeps updating its plan.
	if err := r.core.DismissAuto(ctx, rec.Item.ShortID()); err != nil {
		t.Fatal(err)
	}
	ev.Text = "- [x] routes\n- [ ] auth"
	gone, err := r.core.Record(ctx, ev)
	if err != nil || gone.Item != nil {
		t.Fatalf("a dismissed plan came back: %+v, %v", gone, err)
	}
	if auto, _ := r.core.AutoTasks(ctx); len(auto) != 0 {
		t.Fatalf("noticed after dismiss = %d", len(auto))
	}
}

func TestAToolsPlanOnABranchWithATaskBecomesANoteUnderIt(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.MCP = true })
	ctx := t.Context()
	mine, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API", Body: "my words\n", Links: map[string]string{"repo": "/code/r", "branch": "feat/ops"}})
	plan := contract.Event{Kind: contract.EventPlan, Tool: "claude", Session: "s1", Title: "Wire the routes", Text: "- [ ] routes", Repo: "/code/r", Branch: "feat/ops"}
	got, err := r.core.Report(ctx, plan)
	if err != nil || !got.Matched || got.Item.Type != item.Note || got.Item.Parent != mine.ID.String() ||
		got.Item.Author != "tool:claude" || !strings.Contains(got.Item.Body, "- [ ] routes") {
		t.Fatalf("report = %+v, %v", got, err)
	}
	// The tool's next report updates its note; the person's task is untouched.
	plan.Text = "- [x] routes"
	again, err := r.core.Report(ctx, plan)
	if err != nil || again.Item.ID != got.Item.ID || !strings.Contains(again.Item.Body, "- [x] routes") {
		t.Fatalf("again = %+v, %v", again, err)
	}
	now, _ := r.core.Get(ctx, mine.ShortID())
	if now.Title != "Ops API" || now.Body != "my words\n" {
		t.Fatalf("the person's task changed: %+v", now)
	}
	tasks, _ := r.core.List(ctx, contract.Filter{Type: item.Task})
	if len(tasks) != 1 {
		t.Fatalf("a parallel task was made: %d tasks", len(tasks))
	}
}

func TestAToolsPlanStillMakesATaskWhenNothingElseOwnsTheBranch(t *testing.T) {
	r := newRigWith(t, func(o *core.Options) { o.MCP = true })
	ctx := t.Context()
	// The tool's own earlier task, a finished task and one on main don't count.
	_, _ = r.core.Report(ctx, contract.Event{Kind: contract.EventPlan, Tool: "claude", Session: "s1", Title: "One", Text: "a", Repo: "/code/r", Branch: "feat/ops"})
	done, _ := r.core.Add(ctx, core.AddRequest{Title: "Old", Links: map[string]string{"repo": "/code/r", "branch": "feat/old"}})
	_, _ = r.core.Move(ctx, done.ShortID(), lifecycle.Moving, "")
	_, _ = r.core.Move(ctx, done.ShortID(), lifecycle.Done, "")
	_, _ = r.core.Add(ctx, core.AddRequest{Title: "Main work", Links: map[string]string{"repo": "/code/r", "branch": "main"}})
	for _, ev := range []contract.Event{
		{Kind: contract.EventPlan, Tool: "claude", Session: "s2", Title: "Two", Text: "b", Repo: "/code/r", Branch: "feat/ops"},
		{Kind: contract.EventPlan, Tool: "claude", Session: "s3", Title: "Three", Text: "c", Repo: "/code/r", Branch: "feat/old"},
		{Kind: contract.EventPlan, Tool: "claude", Session: "s4", Title: "Four", Text: "d", Repo: "/code/r", Branch: "main"},
	} {
		got, err := r.core.Report(ctx, ev)
		if err != nil || got.Matched || got.Item.Type != item.Task || !got.Created {
			t.Fatalf("%s: %+v, %v", ev.Title, got, err)
		}
	}
}
