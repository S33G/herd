package core_test

import (
	"errors"
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func captureRig(t *testing.T) rig {
	t.Helper()
	return newRigWith(t, func(o *core.Options) { o.QuickCapture = true })
}

func TestQuickCaptureIsOffByDefault(t *testing.T) {
	r := newRig(t)
	_, err := r.core.Capture(t.Context(), "an idea")
	var off *core.ModuleOffError
	if !errors.As(err, &off) || off.Key != "quick_capture" {
		t.Fatalf("got %v", err)
	}
}

func TestCaptureMakesAFreeNoteFromTheFirstLine(t *testing.T) {
	r := captureRig(t)
	it, err := r.core.Capture(t.Context(), "Ferry timetable scraper?\nThe council publishes a PDF.\n")
	if err != nil {
		t.Fatal(err)
	}
	if it.Type != item.Note || it.Parent != "" || it.Title != "Ferry timetable scraper?" || it.Body != "The council publishes a PDF." {
		t.Fatalf("got %+v", it)
	}
	if _, err := r.core.Capture(t.Context(), "  \n "); err == nil {
		t.Fatal("captured nothing")
	}
}

func TestPromoteFileAndClear(t *testing.T) {
	r := captureRig(t)
	ctx := t.Context()
	task, _ := r.core.Add(ctx, core.AddRequest{Title: "Gantry ops API"})

	idea, _ := r.core.Capture(ctx, "Price tracker spike")
	promoted, err := r.core.Promote(ctx, idea.ShortID())
	if err != nil || promoted.Type != item.Task || promoted.State != lifecycle.Captured || promoted.ID != idea.ID {
		t.Fatalf("promote: %+v, %v", promoted, err)
	}
	if _, err := r.core.Promote(ctx, task.ShortID()); err == nil {
		t.Fatal("promoted a task")
	}

	fact, _ := r.core.Capture(ctx, "Rate limit is 60/min")
	filed, err := r.core.File(ctx, fact.ShortID(), task.ShortID())
	if err != nil || filed.Parent != task.ID.String() {
		t.Fatalf("file: %+v, %v", filed, err)
	}

	junk, _ := r.core.Capture(ctx, "asdf")
	if err := r.core.Clear(ctx, junk.ShortID()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Get(ctx, junk.ShortID()); !errors.Is(err, contract.ErrNotFound) {
		t.Fatalf("cleared note still there: %v", err)
	}
	if err := r.core.Clear(ctx, task.ShortID()); err == nil {
		t.Fatal("cleared a task: only notes can be cleared")
	}
}
