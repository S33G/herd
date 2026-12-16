package api_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"herd/internal/api"
	"herd/internal/config"
)

// TestConcurrentConfigEditsAreAllKept fires many config edits at once.
// Each loads, changes and saves the file; none may save over another's
// change from a stale copy.
func TestConcurrentConfigEditsAreAllKept(t *testing.T) {
	ctx := t.Context()
	c, home := spacesFixture(t)
	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			if err := c.CreateSpace(ctx, fmt.Sprintf("s%02d", i)); err != nil {
				t.Error(err)
			}
			if err := c.PinProject(ctx, filepath.Join(home, fmt.Sprintf("p%02d", i)), true); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(disk.Spaces) != n || len(disk.Git.Pinned) != n {
		t.Fatalf("kept %d spaces and %d pins, want %d of each", len(disk.Spaces), len(disk.Git.Pinned), n)
	}
}

// TestConcurrentCreatesOfOneSpaceConflict creates the same space many
// times at once: exactly one wins, the rest are told it already exists.
func TestConcurrentCreatesOfOneSpaceConflict(t *testing.T) {
	ctx := t.Context()
	c, _ := spacesFixture(t)
	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, conflicts := 0, 0
	start := make(chan struct{})
	for range n {
		wg.Go(func() {
			<-start
			err := c.CreateSpace(ctx, "work")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if statusOf(err) == 409 {
				conflicts++
			} else {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if ok != 1 || conflicts != n-1 {
		t.Fatalf("%d created, %d conflicts; want 1 and %d", ok, conflicts, n-1)
	}
}

func statusOf(err error) int {
	var se *api.StatusError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}
