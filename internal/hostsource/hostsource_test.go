package hostsource_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/hostsource"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type marks struct {
	mu sync.Mutex
	m  map[string]string
}

func (b *marks) Bookmark(_ context.Context, k string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m[k], nil
}

func (b *marks) SetBookmark(_ context.Context, k, v string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]string{}
	}
	b.m[k] = v
	return nil
}

// host answers with whatever the test last set.
type host struct {
	mu       sync.Mutex
	reviews  []hostsource.Review
	complete bool
	err      error
}

func (h *host) Name() string { return "github" }

func (h *host) Reviews(context.Context) ([]hostsource.Review, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reviews), h.complete, h.err
}

func (h *host) set(complete bool, err error, rs ...hostsource.Review) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reviews, h.complete, h.err = rs, complete, err
}

var (
	r12 = hostsource.Review{Key: "o/r#12", Title: "Review #12: Fix login (o/r)", URL: "https://github.com/o/r/pull/12"}
	r13 = hostsource.Review{Key: "o/r#13", Title: "Review #13: Docs (o/r)", URL: "https://github.com/o/r/pull/13", Branch: "docs"}
)

type rig struct {
	clk    *clock.Fake
	host   *host
	events chan contract.Event
	logs   chan string
}

func start(t *testing.T) *rig {
	t.Helper()
	r := &rig{clk: clock.NewFake(t0), host: &host{complete: true}, events: make(chan contract.Event, 64), logs: make(chan string, 8)}
	src := &hostsource.Source{
		Host: r.host, Every: 5 * time.Minute, Clock: r.clk, Marks: &marks{},
		Logf: func(f string, a ...any) { r.logs <- f },
	}
	r.host.set(true, nil, r12, r13)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- src.Start(ctx, func(e contract.Event) { r.events <- e }) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Start returned %v", err)
		}
	})
	return r
}

func (r *rig) next(t *testing.T, n int) []contract.Event {
	t.Helper()
	var got []contract.Event
	for len(got) < n {
		select {
		case e := <-r.events:
			got = append(got, e)
		case <-time.After(5 * time.Second):
			t.Fatalf("got %d events, want %d: %+v", len(got), n, got)
		}
	}
	return got
}

// poll waits for the source to sleep, then wakes it for another look.
func (r *rig) poll(t *testing.T) {
	t.Helper()
	for r.clk.Waiters() == 0 {
		runtime.Gosched()
	}
	r.clk.Advance(5 * time.Minute)
}

func (r *rig) quiet(t *testing.T) {
	t.Helper()
	r.poll(t) // a whole poll goes by
	r.poll(t)
	select {
	case e := <-r.events:
		t.Fatalf("unexpected event %+v", e)
	default:
	}
}

func TestReviewsArriveWaitingAndLeaveDone(t *testing.T) {
	r := start(t)
	got := r.next(t, 2)
	for i, want := range []hostsource.Review{r12, r13} {
		e := got[i]
		if e.Kind != contract.EventReview || e.Source != "github" || e.Session != want.Key || e.Title != want.Title ||
			e.URL != want.URL || e.Branch != want.Branch || e.Subject != contract.ReviewWaiting || !e.Time.Equal(t0) {
			t.Errorf("event %d = %+v", i, e)
		}
	}

	r.quiet(t) // the same reviews again: nothing new

	r.host.set(true, nil, r13)
	r.poll(t)
	if e := r.next(t, 1)[0]; e.Session != r12.Key || e.Subject != contract.ReviewDone {
		t.Fatalf("gone = %+v", e)
	}

	renamed := r13
	renamed.Title = "Review #13: Docs, take two (o/r)"
	r.host.set(true, nil, renamed)
	r.poll(t)
	if e := r.next(t, 1)[0]; e.Session != r13.Key || e.Title != renamed.Title || e.Subject != contract.ReviewWaiting {
		t.Fatalf("renamed = %+v", e)
	}
}

func TestAPartialAnswerClosesNothing(t *testing.T) {
	r := start(t)
	r.next(t, 2)
	r.host.set(false, nil, r13) // r12 may be on a page we didn't get
	r.quiet(t)
	r.host.set(true, nil, r13)
	r.poll(t)
	if e := r.next(t, 1)[0]; e.Session != r12.Key || e.Subject != contract.ReviewDone {
		t.Fatalf("after a full answer = %+v", e)
	}
}

func TestAFailedLookIsLoggedAndTriedAgain(t *testing.T) {
	r := start(t)
	r.next(t, 2)
	r.host.set(true, errors.New("github answered 502 Bad Gateway"))
	r.poll(t)
	select {
	case <-r.logs:
	case <-time.After(5 * time.Second):
		t.Fatal("the failure wasn't logged")
	}
	r.host.set(true, nil, r12)
	r.poll(t)
	if e := r.next(t, 1)[0]; e.Session != r13.Key || e.Subject != contract.ReviewDone {
		t.Fatalf("after recovering = %+v", e)
	}
}

func TestSourceContract(t *testing.T) {
	contracttest.Source(t, func(t *testing.T) contract.Source {
		h := &host{}
		h.set(true, nil, r12)
		return &hostsource.Source{Host: h, Every: time.Minute, Clock: clock.NewFake(t0), Marks: &marks{}}
	})
}
