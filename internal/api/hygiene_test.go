package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/state"
)

// getBody fetches path from the test server and returns the raw body.
func getBody(t *testing.T, ts *httptest.Server, path string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+path, nil)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck // test
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestZeroTimesAreLeftOut(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	srv := api.NewServer(newCore(t), clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())
	if err := c.WatchProject(ctx, filepath.Join(home, "app")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Add(ctx, api.AddRequest{Title: "On the board"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/projects", "/v1/board"} {
		code, body := getBody(t, ts, path)
		if code != http.StatusOK || strings.Contains(body, "0001-01-01") {
			t.Errorf("%s = %d %s", path, code, body)
		}
	}
}

func TestEveryItemReplyCarriesItsFilePath(t *testing.T) {
	ctx := t.Context()
	co := newCoreWith(t, func(o *core.Options) {
		o.QuickCapture, o.AutoRecord, o.Timebox, o.SessionResume, o.MCP = true, true, true, true, true
	})
	ts := newTestServer(t, api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	c := api.NewClient(ts.URL, ts.Client())
	check := func(what string, it api.Item, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if it.FilePath == "" {
			t.Errorf("%s: no file_path on %+v", what, it)
		}
	}

	note, err := c.Capture(ctx, "a half thought")
	check("capture", note, err)
	task, err := c.Promote(ctx, note.ID)
	check("promote", task, err)
	other, err := c.Capture(ctx, "another thought")
	check("capture", other, err)
	filed, err := c.File(ctx, other.ID, task.ID)
	check("file", filed, err)

	if _, err := co.Record(ctx, contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/noticed"}); err != nil {
		t.Fatal(err)
	}
	card, err := c.Auto(ctx)
	if err != nil || len(card.Items) != 1 {
		t.Fatalf("auto = %+v, %v", card, err)
	}
	check("auto", card.Items[0], nil)
	kept, err := c.Keep(ctx, card.Items[0].ID)
	check("keep", kept, err)

	rec, err := co.Record(ctx, contract.Event{Kind: contract.EventCommit, Repo: "/code/loose", Branch: "b"})
	if err != nil || rec.LooseEnd == "" {
		t.Fatalf("record = %+v, %v", rec, err)
	}
	linked, err := c.LinkLooseEnd(ctx, rec.LooseEnd, task.ID)
	check("link", linked, err)

	if _, err := c.Timebox(ctx, task.ID, api.TimeboxRequest{Action: "start", For: "25m"}); err != nil {
		t.Fatal(err)
	}
	boxes, err := c.Timeboxes(ctx)
	if err != nil || len(boxes) != 1 {
		t.Fatalf("timeboxes = %+v, %v", boxes, err)
	}
	check("timeboxes", boxes[0].Item, nil)

	res, err := c.Resume(ctx, task.ID)
	check("resume", res.Task, err)

	rep, err := c.Report(ctx, api.ReportRequest{Kind: "plan", Tool: "claude", Key: "k1", Title: "Reported plan", Text: "do it"})
	check("report", rep.Item, err)
}

func TestProjectsReportsStoreErrors(t *testing.T) {
	var sdb *state.DB
	co := newCoreWith(t, func(o *core.Options) { sdb = o.State })
	ts := newTestServer(t, api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	if err := sdb.Close(); err != nil {
		t.Fatal(err)
	}
	if code, body := getBody(t, ts, "/v1/projects"); code < 400 {
		t.Fatalf("projects with a broken state db = %d %s", code, body)
	}
}

func TestStorageFailuresAreServerErrors(t *testing.T) {
	co := newCoreWith(t, nil)
	ts := newTestServer(t, api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	c := api.NewClient(ts.URL, ts.Client())
	ctx := t.Context()
	// A user mistake is still the client's fault.
	if _, err := c.Add(ctx, api.AddRequest{Title: "  "}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Fatalf("empty title = %v, want 422", err)
	}
	it, err := c.Add(ctx, api.AddRequest{Title: "Saved"})
	if err != nil {
		t.Fatal(err)
	}
	// Take the item's folder away, so the next save can't be written.
	if err := os.RemoveAll(filepath.Dir(it.FilePath)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Add(ctx, api.AddRequest{Title: "Can't be saved"}); statusOf(err) != http.StatusInternalServerError {
		t.Fatalf("add with no folder to write to = %v, want 500", err)
	}
}
