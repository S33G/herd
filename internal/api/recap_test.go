package api_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
)

func TestRecapOverTheAPI(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	it, _ := c.Add(ctx, api.AddRequest{Title: "Ops API"})
	_, _ = c.Move(ctx, it.ShortID, "moving", "")
	_, _ = c.Move(ctx, it.ShortID, "done", "")

	rep, err := c.Recap(ctx, api.RecapOptions{By: "day"})
	if err != nil || len(rep.Wins) != 1 || rep.Wins[0] != "Ops API" || rep.By != "day" || len(rep.Rows) != 1 {
		t.Fatalf("recap = %+v, %v", rep, err)
	}
	var se *api.StatusError
	if _, err := c.Recap(ctx, api.RecapOptions{By: "colour"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("bad grouping = %v", err)
	}
	if _, err := c.Recap(ctx, api.RecapOptions{Back: -1}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("negative weeks back = %v", err)
	}
}

func TestRecapAsMarkdown(t *testing.T) {
	srv := httptest.NewServer(api.NewServer(newCore(t), clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	res, err := srv.Client().Get(srv.URL + "/v1/recap?format=markdown")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // test
	body, _ := io.ReadAll(res.Body)
	if res.Header.Get("Content-Type") != "text/markdown; charset=utf-8" || !strings.HasPrefix(string(body), "# Week of ") {
		t.Fatalf("%s\n%s", res.Header.Get("Content-Type"), body)
	}
}
