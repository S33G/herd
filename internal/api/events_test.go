package api_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/git"
)

// eventsRig is a server over a core with the given options, with its live
// feed already open.
func eventsRig(t *testing.T, tweak func(*core.Options)) (*core.Core, *api.Client, <-chan api.Event) {
	t.Helper()
	co := newCoreWith(t, tweak)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return co, c, events
}

// waitEvent skips other events until one of kind arrives, about the item
// with id if any is given.
func waitEvent(t *testing.T, events <-chan api.Event, kind string, id ...string) api.Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind == kind && (len(id) == 0 || ev.ID == id[0]) {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", kind)
		}
	}
}

func TestTimeboxEventsCarryTheTask(t *testing.T) {
	_, c, events := eventsRig(t, func(o *core.Options) { o.Timebox = true })
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Boxed"})
	if _, err := c.Timebox(ctx, it.ID, api.TimeboxRequest{Action: "start", For: "25m"}); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, events, "timebox.changed"); ev.ID != it.ID {
		t.Fatalf("timebox.changed id = %q, want %q", ev.ID, it.ID)
	}
	if err := func() error {
		_, err := c.Timebox(ctx, it.ID, api.TimeboxRequest{Action: "cancel"})
		return err
	}(); err != nil {
		t.Fatal(err)
	}
	if ev := waitEvent(t, events, "timebox.changed"); ev.ID != it.ID {
		t.Fatalf("timebox.changed on cancel id = %q, want %q", ev.ID, it.ID)
	}
}

func TestSweptAndAutoRecordedEventsCarryTheItem(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	co, c, events := eventsRig(t, func(o *core.Options) { o.Clock = clk; o.AutoRecord = true })
	ctx := t.Context()
	rec, err := co.Record(ctx, contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/noticed"})
	if err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, events, "item.auto_recorded")
	if ev.ID != rec.Item.ID.String() || ev.Item == nil || ev.Item.Title != rec.Item.Title {
		t.Fatalf("auto_recorded = %+v", ev)
	}
	it, _ := c.Add(ctx, api.AddRequest{Title: "Going quiet"})
	if _, err := c.Move(ctx, it.ID, "moving", ""); err != nil {
		t.Fatal(err)
	}
	clk.Advance(100 * time.Hour)
	if _, err := co.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	ev = waitEvent(t, events, "item.swept", it.ID)
	if ev.ID != it.ID || ev.Item == nil || ev.Item.State != "going_cold" {
		t.Fatalf("swept = %+v, item %+v", ev, ev.Item)
	}
}

func TestLooseEndsDismissedByRepoNameTheRepo(t *testing.T) {
	co, c, events := eventsRig(t, nil)
	ctx := t.Context()
	if _, err := co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/a", Branch: "b1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.DismissLooseEndsByRepo(ctx, "/code/a"); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, events, "loose_end.removed")
	if ev.ID != "" || ev.Repo != "/code/a" {
		t.Fatalf("loose_end.removed = %+v, want no id and repo /code/a", ev)
	}
}

func TestRemovedItemsAreAnnouncedOnce(t *testing.T) {
	_, c, events := eventsRig(t, func(o *core.Options) { o.QuickCapture = true })
	ctx := t.Context()
	note, err := c.Capture(ctx, "a half thought")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Clear(ctx, note.ID); err != nil {
		t.Fatal(err)
	}
	marker, _ := c.Add(ctx, api.AddRequest{Title: "marker"})
	removed := 0
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Kind == "item.removed" {
				if ev.ID != note.ID {
					t.Fatalf("removed %q, want %q", ev.ID, note.ID)
				}
				removed++
			}
			if ev.Kind == "item.changed" && ev.ID == marker.ID {
				if removed != 1 {
					t.Fatalf("item.removed sent %d times, want once", removed)
				}
				return
			}
		case <-deadline:
			t.Fatalf("never saw the marker; removed %d times", removed)
		}
	}
}

// mergedRepo is a repo where feat/ops was merged into main with a merge
// commit.
type mergedRepo struct{}

func (mergedRepo) Snapshot(context.Context) (git.Snapshot, error) {
	return git.Snapshot{Path: "/code/x", Branch: "main", Branches: []git.Branch{
		{Name: "main", Head: "m2"}, {Name: "feat/ops", Head: "f1"},
	}}, nil
}

func (mergedRepo) Commits(context.Context, []string, []string, int) ([]git.Commit, error) {
	return nil, nil
}

func (mergedRepo) Changes(context.Context) ([]git.Change, error) { return nil, nil }

func (mergedRepo) Merged(context.Context, string) ([]string, error) {
	return []string{"feat/ops", "main"}, nil
}

func (mergedRepo) OnFirstParent(_ context.Context, _, commit string) (bool, error) {
	return commit != "f1", nil
}

func TestAFinishedTaskIsStreamedWithItsMerge(t *testing.T) {
	co, c, events := eventsRig(t, func(o *core.Options) {
		o.OpenRepo = func(context.Context, string) (core.RepoReader, error) { return mergedRepo{}, nil }
	})
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Ops", Links: map[string]string{"repo": "/code/x", "branch": "feat/ops"}})
	if _, err := c.Move(ctx, it.ID, "moving", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := co.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, events, "item.finished", it.ID)
	if ev.Item == nil || ev.Item.State != "done" || ev.From != "moving" ||
		ev.Cause != "merged" || ev.Branch != "feat/ops" || ev.Repo != "/code/x" {
		t.Fatalf("got %+v", ev)
	}
}
