package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
)

func TestToolsReportOverTheAPI(t *testing.T) {
	co := newCoreWith(t, func(o *core.Options) { o.MCP = true })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	got, err := c.Report(ctx, api.ReportRequest{Kind: "plan", Tool: "codex", Title: "Ops API", Text: "- [ ] routes", Repo: "/code/r"})
	if err != nil || !got.Created || got.Item.Author != "tool:codex" || !got.Item.Plan {
		t.Fatalf("plan = %+v, %v", got, err)
	}
	note, err := c.Report(ctx, api.ReportRequest{Kind: "note", Tool: "codex", Text: "60/min", Parent: got.Item.ShortID})
	if err != nil || note.Item.Type != "note" || note.Item.Parent != got.Item.ID {
		t.Fatalf("note = %+v, %v", note, err)
	}
	var se *api.StatusError
	if _, err := c.Report(ctx, api.ReportRequest{Kind: "commit", Tool: "codex", Title: "x"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %v", err)
	}
	if _, err := c.Report(ctx, api.ReportRequest{Kind: "plan", Title: "x"}); !errors.As(err, &se) || se.Code != http.StatusUnprocessableEntity {
		t.Fatalf("no tool: %v", err)
	}
}
