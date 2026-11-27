package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
	"herd/internal/index"
	"herd/internal/state"
	"herd/internal/store/fsstore"
)

func newCore(t *testing.T) *core.Core {
	t.Helper()
	return newCoreWith(t, nil)
}

func newCoreWith(t *testing.T, tweak func(*core.Options)) *core.Core {
	t.Helper()
	dir := t.TempDir()
	st, err := fsstore.Open(filepath.Join(dir, "items"))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	sdb, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sdb.Close() })
	o := core.Options{Clock: clock.NewFake(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)), Store: st, Index: ix, State: sdb}
	if tweak != nil {
		tweak(&o)
	}
	c, err := core.New(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newClient(t *testing.T) *api.Client {
	t.Helper()
	srv := httptest.NewServer(api.NewServer(newCore(t), clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	return api.NewClient(srv.URL, srv.Client())
}

func TestAddGetAndList(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	it, err := c.Add(ctx, api.AddRequest{Title: "Price tracker spike", Spaces: []string{"personal"}})
	if err != nil {
		t.Fatal(err)
	}
	if it.State != "captured" || it.Column != "todo" || len(it.ShortID) != 4 {
		t.Fatalf("got %+v", it)
	}
	got, err := c.Get(ctx, it.ShortID)
	if err != nil || got.ID != it.ID {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if _, err := c.Add(ctx, api.AddRequest{Type: "note", Title: "a thought"}); err != nil {
		t.Fatal(err)
	}
	tasks, err := c.List(ctx, api.ListOptions{Type: "task"})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("list tasks: %v, %v", tasks, err)
	}
	inSpace, _ := c.List(ctx, api.ListOptions{Space: "personal"})
	if len(inSpace) != 1 {
		t.Fatalf("list space: %v", inSpace)
	}
}

func TestErrorsCarryStatusAndMessage(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	cases := []struct {
		name string
		call func() error
		code int
	}{
		{"unknown item", func() error { _, err := c.Get(ctx, "zzzz"); return err }, http.StatusNotFound},
		{"empty title", func() error { _, err := c.Add(ctx, api.AddRequest{}); return err }, http.StatusUnprocessableEntity},
		{"bad type", func() error { _, err := c.Add(ctx, api.AddRequest{Title: "x", Type: "epic"}); return err }, http.StatusBadRequest},
		{"bad state", func() error { _, err := c.Move(ctx, "zzzz", "doing", ""); return err }, http.StatusBadRequest},
		{"bad state filter", func() error { _, err := c.List(ctx, api.ListOptions{States: []string{"nope"}}); return err }, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var se *api.StatusError
			if err := tc.call(); !errors.As(err, &se) || se.Code != tc.code || se.Message == "" {
				t.Fatalf("got %v, want status %d", err, tc.code)
			}
		})
	}
}

func TestMoveAndSearch(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "deploy the scheduler"})
	moved, err := c.Move(ctx, it.ShortID, "moving", "")
	if err != nil || moved.Column != "doing" {
		t.Fatalf("move: %+v, %v", moved, err)
	}
	found, err := c.Search(ctx, api.SearchOptions{Text: "sched", States: []string{"moving"}})
	if err != nil || len(found) != 1 || found[0].ID != it.ID {
		t.Fatalf("search: %v, %v", found, err)
	}
	if err := c.Rescan(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestEventsStreamChanges(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	events, err := c.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	it, _ := c.Add(ctx, api.AddRequest{Title: "live"})
	select {
	case ev := <-events:
		if ev.Kind != "item.changed" || ev.ID != it.ID || ev.Item == nil || ev.Item.Title != "live" {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
}

// socketPath is short enough for the Unix socket path limit.
func socketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "herd")
	if err != nil {
		t.Fatal(err)
	}
	if len(dir) > 80 {
		_ = os.Remove(dir)
		if dir, err = os.MkdirTemp("/tmp", "herd"); err != nil {
			t.Skip("no short temp dir for a socket:", err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "herd.sock")
}

func TestOverAUnixSocket(t *testing.T) {
	path := socketPath(t)
	c := api.Dial(path)
	if _, err := c.Health(t.Context()); !errors.Is(err, api.ErrNotRunning) {
		t.Fatalf("before start: %v", err)
	}

	l, err := api.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: api.NewServer(newCore(t), clock.NewFake(time.Time{}), "v9"), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, want 0600", fi.Mode())
	}
	h, err := c.Health(t.Context())
	if err != nil || h.Version != "v9" {
		t.Fatalf("health: %+v, %v", h, err)
	}
	if _, err := api.Listen(path); !errors.Is(err, api.ErrAlreadyRunning) {
		t.Fatalf("second listen: %v", err)
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	path := socketPath(t)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := api.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
}

func TestEditUndoAndBoard(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "first", Spaces: []string{"work"}})
	title, pinned := "renamed", true
	got, err := c.Edit(ctx, it.ShortID, api.EditRequest{Title: &title, Pinned: &pinned, Links: map[string]string{"repo": "gantry-ops"}})
	if err != nil || got.Title != "renamed" || !got.Pinned || got.Links["repo"] != "gantry-ops" {
		t.Fatalf("edit: %+v, %v", got, err)
	}
	if _, err := c.Move(ctx, it.ShortID, "moving", ""); err != nil {
		t.Fatal(err)
	}
	b, err := c.Board(ctx, "work", false)
	if err != nil || len(b.Doing) != 1 || len(b.Today) != 1 || b.Today[0].Title != "renamed" || b.Doing[0].LastActivity.IsZero() {
		t.Fatalf("board: %+v, %v", b, err)
	}
	if other, _ := c.Board(ctx, "personal", false); len(other.Doing) != 0 {
		t.Fatalf("space filter ignored: %+v", other)
	}
	var se *api.StatusError
	if _, err := c.Undo(ctx, it.ShortID); !errors.As(err, &se) || se.Code != http.StatusUnprocessableEntity {
		t.Fatalf("undo with nothing swept: %v", err)
	}
}
