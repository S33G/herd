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

func TestTimeboxesOverTheAPI(t *testing.T) {
	co := newCoreWith(t, func(o *core.Options) { o.Timebox = true })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Ops API"})

	box, err := c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "start", For: "25m"})
	if err != nil || !box.Running || box.BudgetSeconds != 25*60 || box.RemainingSeconds != 25*60 || box.Item.ShortID != it.ShortID {
		t.Fatalf("start = %+v %v", box, err)
	}
	if box, err = c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "extend", For: "5m"}); err != nil || box.BudgetSeconds != 30*60 {
		t.Fatalf("extend = %+v %v", box, err)
	}
	if box, err = c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "pause"}); err != nil || box.Running {
		t.Fatalf("pause = %+v %v", box, err)
	}
	boxes, err := c.Timeboxes(ctx)
	if err != nil || len(boxes) != 1 || boxes[0].Item.Title != "Ops API" {
		t.Fatalf("list = %+v %v", boxes, err)
	}
	if _, err := c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "cancel"}); err != nil {
		t.Fatal(err)
	}
	var se *api.StatusError
	if _, err := c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "pause"}); !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Fatalf("pause with no box: %v", err)
	}
	if _, err := c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "start", For: "soon"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("bad length: %v", err)
	}
	if _, err := c.Timebox(ctx, it.ShortID, api.TimeboxRequest{Action: "dance"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("bad action: %v", err)
	}
}
