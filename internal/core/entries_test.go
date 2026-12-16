package core_test

import (
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/lifecycle"
)

func TestEntriesOfMatchesEntries(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	a, _ := r.core.Add(ctx, core.AddRequest{Title: "A"})
	if _, err := r.core.Move(ctx, a.ShortID(), lifecycle.Moving, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.core.Add(ctx, core.AddRequest{Title: "B"}); err != nil {
		t.Fatal(err)
	}
	want, err := r.core.Entries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := r.core.List(ctx, contract.Filter{})
	got, err := r.core.EntriesOf(ctx, all)
	if err != nil || len(got) != len(want) {
		t.Fatalf("EntriesOf = %v, %v", got, err)
	}
	for i := range want {
		if got[i].Item.ID != want[i].Item.ID || !got[i].LastActivity.Equal(want[i].LastActivity) {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
