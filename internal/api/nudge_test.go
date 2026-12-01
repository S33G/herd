package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
)

func TestNudgeAndDigestOverTheAPI(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	if n, err := c.Nudge(ctx, ""); err != nil || n != nil {
		t.Fatalf("nudge with nothing to ask: %+v %v", n, err)
	}
	it, _ := c.Add(ctx, api.AddRequest{Title: "Review Ana's MR"})
	_, _ = c.Move(ctx, it.ShortID, "moving", "")
	_, _ = c.Move(ctx, it.ShortID, "needs_you", "")

	n, err := c.Nudge(ctx, "")
	if err != nil || n == nil || n.Kind != "needs_you" || n.Item.ShortID != it.ShortID || !strings.Contains(n.Question, "Review Ana's MR") {
		t.Fatalf("nudge = %+v %v", n, err)
	}
	d, err := c.Digest(ctx, "")
	if err != nil || !strings.Contains(d.Waiting, "Review Ana's MR") {
		t.Fatalf("digest = %+v %v", d, err)
	}

	var se *api.StatusError
	if _, err := c.AnswerNudge(ctx, it.ShortID, api.AnswerRequest{Answer: "park"}); !errors.As(err, &se) || se.Code != http.StatusUnprocessableEntity {
		t.Fatalf("park a needs-you task: %v", err)
	}
	if _, err := c.AnswerNudge(ctx, it.ShortID, api.AnswerRequest{Answer: "later"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Nudge(ctx, ""); n != nil {
		t.Fatalf("still nudging: %+v", n)
	}
}

func TestDigestEventStreams(t *testing.T) {
	co := newCoreWith(t, nil)
	srv := httptest.NewServer(api.NewServer(co, clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	events, err := c.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := co.AnnounceDigest(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-events:
		if ev.Kind != "digest.ready" || ev.Digest == nil || ev.Digest.Win == "" {
			t.Fatalf("got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
}
