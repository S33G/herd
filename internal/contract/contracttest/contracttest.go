// Package contracttest is the shared test kit for Herd's plugin contracts.
// Every implementation, built-in or outside, must pass the suite for its
// contract:
//
//	func TestMyStore(t *testing.T) {
//		contracttest.Store(t, func(t *testing.T) contract.Store { return newMyStore(t) })
//	}
package contracttest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

const wait = 2 * time.Second

func checkInfo(t *testing.T, info contract.Info, kind contract.Kind) {
	t.Helper()
	if err := info.Validate(); err != nil {
		t.Fatalf("Describe() returned invalid info: %v", err)
	}
	if info.Kind != kind {
		t.Fatalf("Describe().Kind = %q, want %q", info.Kind, kind)
	}
	if _, err := contract.Negotiate(contract.CoreVersions[kind], info.Versions); err != nil {
		t.Fatalf("no version in common with the core: %v", err)
	}
}

var seq byte

func newItem(t *testing.T, typ item.Type, title string) item.Item {
	t.Helper()
	seq++
	it, err := item.New(clock.NewFake(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)), bytes.NewReader(bytes.Repeat([]byte{seq}, 16)), typ, title)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// Store runs the Storage contract suite.
func Store(t *testing.T, newStore func(t *testing.T) contract.Store) {
	t.Run("describe", func(t *testing.T) { checkInfo(t, newStore(t).Describe(), contract.KindStorage) })

	t.Run("put then get round-trips", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		it := newItem(t, item.Task, "Round trip")
		it.Spaces = []string{"work"}
		it.Body = "\nbody text\n"
		if err := s.Put(ctx, it); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(ctx, it.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != it.Title || got.Body != it.Body || !slices.Equal(got.Spaces, it.Spaces) || got.State != it.State {
			t.Fatalf("got %+v, want %+v", got, it)
		}
	})

	t.Run("get missing is ErrNotFound", func(t *testing.T) {
		s := newStore(t)
		_, err := s.Get(t.Context(), newItem(t, item.Task, "missing").ID)
		if !errors.Is(err, contract.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("put overwrites", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		it := newItem(t, item.Task, "Before")
		must(t, s.Put(ctx, it))
		it.Title = "After"
		must(t, s.Put(ctx, it))
		got, err := s.Get(ctx, it.ID)
		must(t, err)
		if got.Title != "After" {
			t.Fatalf("title = %q", got.Title)
		}
		all, err := s.List(ctx, contract.Filter{})
		must(t, err)
		if len(all) != 1 {
			t.Fatalf("list has %d items after overwrite, want 1", len(all))
		}
	})

	t.Run("list filters", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		task := newItem(t, item.Task, "A task")
		task.Spaces = []string{"work"}
		parked := newItem(t, item.Task, "Parked")
		parked.State = lifecycle.Parked
		note := newItem(t, item.Note, "A note")
		for _, it := range []item.Item{task, parked, note} {
			must(t, s.Put(ctx, it))
		}
		count := func(f contract.Filter) int {
			xs, err := s.List(ctx, f)
			must(t, err)
			return len(xs)
		}
		if n := count(contract.Filter{}); n != 3 {
			t.Errorf("all = %d, want 3", n)
		}
		if n := count(contract.Filter{Type: item.Note}); n != 1 {
			t.Errorf("notes = %d, want 1", n)
		}
		if n := count(contract.Filter{States: []lifecycle.State{lifecycle.Parked}}); n != 1 {
			t.Errorf("parked = %d, want 1", n)
		}
		if n := count(contract.Filter{Space: "work"}); n != 1 {
			t.Errorf("work = %d, want 1", n)
		}
	})

	t.Run("remove", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		it := newItem(t, item.Note, "Gone soon")
		must(t, s.Put(ctx, it))
		must(t, s.Remove(ctx, it.ID))
		if _, err := s.Get(ctx, it.ID); !errors.Is(err, contract.ErrNotFound) {
			t.Fatalf("after remove, err = %v", err)
		}
	})

	t.Run("watch reports puts and removes", func(t *testing.T) {
		s := newStore(t)
		ctx, cancel := context.WithCancel(t.Context())
		ch, err := s.Watch(ctx)
		must(t, err)
		it := newItem(t, item.Task, "Watched")
		must(t, s.Put(t.Context(), it))
		expect(t, ch, contract.ChangePut, it)
		must(t, s.Remove(t.Context(), it.ID))
		expect(t, ch, contract.ChangeRemove, it)
		cancel()
		deadline := time.After(wait)
		for {
			select {
			case _, ok := <-ch:
				if !ok {
					return
				}
			case <-deadline:
				t.Fatal("watch channel not closed after cancel")
			}
		}
	})
}

func expect(t *testing.T, ch <-chan contract.Change, op contract.ChangeOp, it item.Item) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case c := <-ch:
			if c.ID == it.ID && c.Op == op {
				return
			}
		case <-deadline:
			t.Fatalf("no %s change for %s", op, it.ID)
		}
	}
}

// Source runs the Source contract suite. The source must emit at least one
// event soon after Start and return nil once ctx is cancelled.
func Source(t *testing.T, newSource func(t *testing.T) contract.Source) {
	t.Run("describe", func(t *testing.T) { checkInfo(t, newSource(t).Describe(), contract.KindSource) })

	t.Run("emits and stops on cancel", func(t *testing.T) {
		src := newSource(t)
		ctx, cancel := context.WithCancel(t.Context())
		events := make(chan contract.Event, 64)
		done := make(chan error, 1)
		go func() { done <- src.Start(ctx, func(e contract.Event) { events <- e }) }()

		select {
		case e := <-events:
			if e.Kind == "" || e.Time.IsZero() {
				t.Errorf("event missing kind or time: %+v", e)
			}
		case <-time.After(wait):
			t.Fatal("no event emitted")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Start returned %v after cancel, want nil", err)
			}
		case <-time.After(wait):
			t.Fatal("Start did not return after cancel")
		}
	})
}

// Sink runs the Sink contract suite.
func Sink(t *testing.T, newSink func(t *testing.T) contract.Sink) {
	t.Run("describe", func(t *testing.T) { checkInfo(t, newSink(t).Describe(), contract.KindSink) })

	t.Run("deliver returns a known outcome", func(t *testing.T) {
		out, err := newSink(t).Deliver(t.Context(), contract.Notice{Kind: "nudge", Title: "Keep going?", Time: time.Unix(1, 0)})
		if err != nil {
			t.Fatal(err)
		}
		switch out {
		case contract.OutcomeDelivered, contract.OutcomeActed, contract.OutcomeSnoozed, contract.OutcomeDismissed:
		default:
			t.Fatalf("unknown outcome %q", out)
		}
	})
}

// Handoff runs the HandoffTarget contract suite.
func Handoff(t *testing.T, newTarget func(t *testing.T) contract.HandoffTarget) {
	t.Run("describe", func(t *testing.T) { checkInfo(t, newTarget(t).Describe(), contract.KindHandoff) })

	t.Run("import says where the plan went", func(t *testing.T) {
		plan := newItem(t, item.Task, "Ops API plan")
		file, err := item.Marshal(plan)
		must(t, err)
		where, err := newTarget(t).Import(t.Context(), plan, file)
		must(t, err)
		if where == "" {
			t.Fatal("Import returned no result to show the person")
		}
	})
}

// Nudge runs the NudgeType contract suite. With items is a set the nudge
// type should fire on.
func Nudge(t *testing.T, newNudge func(t *testing.T) contract.NudgeType, items []item.Item) {
	t.Run("describe", func(t *testing.T) { checkInfo(t, newNudge(t).Describe(), contract.KindNudge) })

	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	t.Run("nothing to say about nothing", func(t *testing.T) {
		got, err := newNudge(t).Check(t.Context(), now, nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("fires with kind and time", func(t *testing.T) {
		got, err := newNudge(t).Check(t.Context(), now, items)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 {
			t.Fatal("no notices")
		}
		for _, n := range got {
			if n.Kind == "" || !n.Time.Equal(now) {
				t.Errorf("notice %+v: want a kind and time %v", n, now)
			}
		}
	})
}

// Transport runs the Transport contract suite. newPair returns two
// transports and the address the second listens on.
func Transport(t *testing.T, newPair func(t *testing.T) (a, b contract.Transport, bAddr string)) {
	t.Run("describe", func(t *testing.T) {
		a, _, _ := newPair(t)
		checkInfo(t, a.Describe(), contract.KindTransport)
	})

	t.Run("bytes flow both ways", func(t *testing.T) {
		a, b, addr := newPair(t)
		ln, err := b.Listen(t.Context())
		must(t, err)
		defer ln.Close()

		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			buf := make([]byte, 4)
			if _, err := io.ReadFull(c, buf); err == nil {
				_, _ = c.Write(append(buf, '!'))
			}
		}()

		c, err := a.Dial(t.Context(), addr)
		must(t, err)
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(wait)) //nolint:forbidigo // network deadlines are wall-clock
		_, err = c.Write([]byte("herd"))
		must(t, err)
		got := make([]byte, 5)
		_, err = io.ReadFull(c, got)
		must(t, err)
		if string(got) != "herd!" {
			t.Fatalf("got %q", got)
		}
	})
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
