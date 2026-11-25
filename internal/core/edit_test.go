package core_test

import (
	"errors"
	"testing"
	"time"

	"herd/internal/core"
	"herd/internal/item"
)

func ptr[T any](v T) *T { return &v }

func TestEditChangesOnlyWhatIsGiven(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "old", Body: "keep me\n", Tags: []string{"a"}})
	got, err := r.core.Edit(ctx, it.ShortID(), core.EditRequest{
		Title:        ptr("new"),
		Spaces:       ptr([]string{"work"}),
		Links:        map[string]string{"repo": "gantry-ops", "branch": "feat/x"},
		DoingTimeout: ptr("4h"),
		Pinned:       ptr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "new" || got.Body != "keep me\n" || len(got.Tags) != 1 || got.Spaces[0] != "work" ||
		got.Links["branch"] != "feat/x" || time.Duration(got.DoingTimeout) != 4*time.Hour || !got.Pinned {
		t.Fatalf("got %+v", got)
	}
	got, _ = r.core.Edit(ctx, it.ShortID(), core.EditRequest{Links: map[string]string{"branch": ""}})
	if _, ok := got.Links["branch"]; ok || got.Links["repo"] != "gantry-ops" {
		t.Fatalf("an empty link value should remove it: %v", got.Links)
	}
}

func TestEditRejectsBadValues(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "x"})
	for name, req := range map[string]core.EditRequest{
		"empty title":                   {Title: ptr(" ")},
		"bad timeout":                   {DoingTimeout: ptr("soon")},
		"park a task that isn't parked": {ParkUntil: ptr("2027-01-05")},
	} {
		if _, err := r.core.Edit(ctx, it.ShortID(), req); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestToolsNeverOverwriteWhatAPersonWrote(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	mine, _ := r.core.Add(ctx, core.AddRequest{Title: "mine", Body: "my words\n"})
	_, err := r.core.Edit(ctx, mine.ShortID(), core.EditRequest{By: "tool:claude-code", Body: ptr("rewritten\n")})
	if !errors.Is(err, core.ErrWrittenByYou) {
		t.Fatalf("got %v", err)
	}
	// Linking is allowed: it adds, it doesn't overwrite.
	if _, err := r.core.Edit(ctx, mine.ShortID(), core.EditRequest{By: "tool:git", Links: map[string]string{"branch": "feat/y"}}); err != nil {
		t.Fatalf("link by a tool refused: %v", err)
	}
	auto, _ := r.core.Add(ctx, core.AddRequest{Title: "auto", Origin: item.Auto})
	if _, err := r.core.Edit(ctx, auto.ShortID(), core.EditRequest{By: "tool:git", Title: ptr("better auto title")}); err != nil {
		t.Fatalf("tool edit of an auto item refused: %v", err)
	}
}
