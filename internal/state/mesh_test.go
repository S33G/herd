package state_test

import (
	"strings"
	"testing"
	"time"

	"herd/internal/state"
)

func TestMeshItemsKeepAChangeOrder(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if _, ok, err := db.MeshItem(ctx, "a"); ok || err != nil {
		t.Fatalf("fresh: %v %v", ok, err)
	}
	for _, r := range []state.MeshRecord{
		{ID: "a", Stamp: "1", Base: "b1", Sum: "s1"},
		{ID: "b", Stamp: "2", Base: "b2", Sum: "s2"},
		{ID: "a", Stamp: "3", Base: "b1", Sum: "s3", Other: "their body", OtherFrom: "devbox", Seen: []string{"b0", "b1"}},
	} {
		if err := db.PutMeshItem(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, _ := db.MeshItem(ctx, "a")
	if !ok || got.Stamp != "3" || got.Other != "their body" || got.OtherFrom != "devbox" || got.Seq != 3 || strings.Join(got.Seen, " ") != "b0 b1" {
		t.Fatalf("a = %+v", got)
	}
	changes, err := db.MeshChanges(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || changes[0].ID != "b" || changes[1].ID != "a" {
		t.Fatalf("changes = %+v", changes)
	}
	if after, _ := db.MeshChanges(ctx, changes[0].Seq, 10); len(after) != 1 || after[0].ID != "a" {
		t.Fatalf("after b: %+v", after)
	}
	if one, _ := db.MeshChanges(ctx, 0, 1); len(one) != 1 {
		t.Fatalf("limit: %+v", one)
	}
	all, _ := db.MeshItems(ctx)
	if len(all) != 2 || all["b"].Sum != "s2" {
		t.Fatalf("all = %+v", all)
	}
}

func TestMeshPeers(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if p, _ := db.MeshPeer(ctx, "devbox"); p.Cursor != 0 {
		t.Fatalf("fresh = %+v", p)
	}
	if err := db.SetMeshPeer(ctx, state.MeshPeer{Name: "devbox", Cursor: 7, OKAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetMeshPeer(ctx, state.MeshPeer{Name: "devbox", Cursor: 7, OKAt: at, Err: "refused", ErrAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	p, _ := db.MeshPeer(ctx, "devbox")
	if p.Cursor != 7 || !p.OKAt.Equal(at) || p.Err != "refused" {
		t.Fatalf("got %+v", p)
	}
	peers, _ := db.MeshPeers(ctx)
	if len(peers) != 1 {
		t.Fatalf("peers = %+v", peers)
	}
}

func TestMeshReports(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	for _, data := range []string{"old", "new"} {
		if err := db.SetMeshReport(ctx, "devbox", data, at); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := db.MeshReports(ctx)
	if len(got) != 1 || got["devbox"].Data != "new" || !got["devbox"].At.Equal(at) {
		t.Fatalf("got %+v", got)
	}
}

func TestMergeNudgeKeepsTheLaterOfEach(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	t1 := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	t2 := t1.Add(24 * time.Hour)
	_ = db.SnoozeNudge(ctx, "x", t2)
	if err := db.MergeNudge(ctx, "x", state.NudgeMark{SnoozedUntil: t1, DismissedAt: t1}); err != nil {
		t.Fatal(err)
	}
	if err := db.MergeNudge(ctx, "y", state.NudgeMark{DismissedAt: t1}); err != nil {
		t.Fatal(err)
	}
	m, _ := db.NudgeMarks(ctx)
	if !m["x"].SnoozedUntil.Equal(t2) || !m["x"].DismissedAt.Equal(t1) || !m["y"].DismissedAt.Equal(t1) {
		t.Fatalf("marks = %+v", m)
	}
}
