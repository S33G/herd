package core_test

import (
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/leftover"
)

func TestLeftoversBecomeLooseEndsAndGoWhenTheWorkDoes(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	events := r.core.Subscribe(ctx)
	old := r.clock.Now().Add(-40 * 24 * time.Hour)
	stash := leftover.Finding{Kind: leftover.KindOldStash, Key: "stash:1:idea", Subject: "idea", Since: old}
	spike := leftover.Finding{Kind: leftover.KindUnpushed, Key: "branch:spike", Branch: "spike", Subject: "never pushed", Since: old}
	if err := r.core.RecordLeftovers(ctx, "/code/x", []leftover.Finding{stash, spike}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ev := <-events; ev.Kind != core.LooseEndAdded || ev.LooseEnd == "" {
			t.Fatalf("event = %+v", ev)
		}
	}
	les, _ := r.core.LooseEnds(ctx)
	if len(les) != 2 {
		t.Fatalf("loose ends = %+v", les)
	}
	var spikeID string
	for _, le := range les {
		if le.Kind == leftover.KindUnpushed {
			spikeID = le.ID
		}
	}

	// Linking an unpushed branch to a task links the branch and puts the
	// loose end away for good, even though the commits are still unpushed.
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Spike"})
	linked, err := r.core.LinkLooseEnd(ctx, spikeID, it.ShortID())
	if err != nil {
		t.Fatal(err)
	}
	if linked.Links["repo"] != "/code/x" || linked.Links["branch"] != "spike" {
		t.Fatalf("links = %v", linked.Links)
	}
	_ = r.core.RecordLeftovers(ctx, "/code/x", []leftover.Finding{stash, spike})
	if les, _ := r.core.LooseEnds(ctx); len(les) != 1 || les[0].Kind != leftover.KindOldStash {
		t.Fatalf("after linking = %+v", les)
	}

	// The stash is dropped: its loose end goes.
	_ = r.core.RecordLeftovers(ctx, "/code/x", []leftover.Finding{spike})
	if les, _ := r.core.LooseEnds(ctx); len(les) != 0 {
		t.Fatalf("after the stash went = %+v", les)
	}
}
