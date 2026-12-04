package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/core"
)

func TestAutoRecordedTasksOverTheAPI(t *testing.T) {
	co := newCoreWith(t, func(o *core.Options) { o.AutoRecord = true })
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	ctx := t.Context()

	card, err := c.Auto(ctx)
	if err != nil || card.Summary != "" || len(card.Items) != 0 {
		t.Fatalf("empty card = %+v, %v", card, err)
	}
	for _, b := range []string{"feat/one-thing", "feat/two-thing", "feat/red-fish"} {
		if _, err := co.Record(ctx, contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: b}); err != nil {
			t.Fatal(err)
		}
	}
	card, _ = c.Auto(ctx)
	if card.Summary != "Herd noticed 3 things" || len(card.Items) != 3 || card.Items[0].Origin != "auto" {
		t.Fatalf("card = %+v", card)
	}
	kept, err := c.Keep(ctx, card.Items[0].ShortID)
	if err != nil || kept.Origin != "manual" {
		t.Fatalf("keep = %+v, %v", kept, err)
	}
	if err := c.DismissAuto(ctx, card.Items[1].ShortID); err != nil {
		t.Fatal(err)
	}
	card, _ = c.Auto(ctx)
	if card.Summary != "Herd noticed 1 thing" {
		t.Fatalf("card = %+v", card)
	}
	var se *api.StatusError
	if err := c.DismissAuto(ctx, kept.ShortID); !errors.As(err, &se) || se.Code != http.StatusConflict {
		t.Fatalf("dismiss a kept task = %v", err)
	}
}
