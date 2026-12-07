package state_test

import (
	"testing"

	"herd/internal/state"
)

func TestToolReports(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if _, ok, err := db.ToolReport(ctx, "codex", "plan-1"); err != nil || ok {
		t.Fatalf("fresh = %v, %v", ok, err)
	}
	want := state.Report{Tool: "codex", Key: "plan-1", Item: "item1", Sum: "abc", At: t0}
	if err := db.SetToolReport(ctx, want); err != nil {
		t.Fatal(err)
	}
	want.Sum = "def"
	if err := db.SetToolReport(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.ToolReport(ctx, "codex", "plan-1")
	if err != nil || !ok || got.Item != "item1" || got.Sum != "def" || !got.At.Equal(t0) {
		t.Fatalf("got %+v, %v, %v", got, ok, err)
	}
	if _, ok, _ := db.ToolReport(ctx, "claude-code", "plan-1"); ok {
		t.Fatal("one tool's key matched another tool's report")
	}
}
