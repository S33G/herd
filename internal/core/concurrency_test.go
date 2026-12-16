package core_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/item"
)

// TestConcurrentUpdatesKeepEveryChange has many writers each add their own
// tag to one item at once. Every tag must survive: no writer may save over
// another's change from a stale copy.
func TestConcurrentUpdatesKeepEveryChange(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, err := r.core.Add(ctx, core.AddRequest{Title: "Busy"})
	if err != nil {
		t.Fatal(err)
	}
	const writers = 24
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range writers {
		wg.Go(func() {
			<-start
			_, err := r.core.Update(ctx, it.ID.String(), func(x *item.Item) error {
				x.Tags = append(x.Tags, fmt.Sprintf("t%02d", i))
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	got, err := r.core.Get(ctx, it.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	for i := range writers {
		if want := fmt.Sprintf("t%02d", i); !slices.Contains(got.Tags, want) {
			t.Fatalf("lost %s: tags = %v", want, got.Tags)
		}
	}
}

// TestOnlyOneTimeboxStartsAtOnce races two starts on different tasks.
// Exactly one may win.
func TestOnlyOneTimeboxStartsAtOnce(t *testing.T) {
	for range 10 {
		r := boxRig(t, false)
		ctx := t.Context()
		a, _ := r.core.Add(ctx, core.AddRequest{Title: "A"})
		b, _ := r.core.Add(ctx, core.AddRequest{Title: "B"})
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i, ref := range []string{a.ID.String(), b.ID.String()} {
			wg.Go(func() {
				<-start
				_, errs[i] = r.core.StartTimebox(ctx, ref, 25*time.Minute)
			})
		}
		close(start)
		wg.Wait()
		boxes, err := r.core.Timeboxes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		running := 0
		for _, bx := range boxes {
			if bx.Running() {
				running++
			}
		}
		if running != 1 || (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("running boxes = %d, errors = %v", running, errs)
		}
	}
}
