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

func TestQuickCaptureOverTheAPI(t *testing.T) {
	co := newCoreWith(t, func(o *core.Options) { o.QuickCapture = true })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	task, _ := c.Add(ctx, api.AddRequest{Title: "Gantry ops API"})
	idea, err := c.Capture(ctx, "Price tracker spike")
	if err != nil || idea.Type != "note" {
		t.Fatalf("capture: %+v, %v", idea, err)
	}
	if got, err := c.Promote(ctx, idea.ShortID); err != nil || got.Type != "task" {
		t.Fatalf("promote: %+v, %v", got, err)
	}
	fact, _ := c.Capture(ctx, "Rate limit is 60/min")
	if got, err := c.File(ctx, fact.ShortID, task.ShortID); err != nil || got.Parent != task.ID {
		t.Fatalf("file: %+v, %v", got, err)
	}
	junk, _ := c.Capture(ctx, "asdf")
	if err := c.Clear(ctx, junk.ShortID); err != nil {
		t.Fatal(err)
	}
	var se *api.StatusError
	if _, err := c.Get(ctx, junk.ShortID); !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Fatalf("cleared note: %v", err)
	}
}

func TestQuickCaptureOffSaysHowToSwitchItOn(t *testing.T) {
	c := newClient(t)
	_, err := c.Capture(t.Context(), "an idea")
	var se *api.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusForbidden || se.Message == "" {
		t.Fatalf("got %v", err)
	}
}
