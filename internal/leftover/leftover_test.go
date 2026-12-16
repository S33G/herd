package leftover_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"herd/internal/git"
	"herd/internal/leftover"
)

var now = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func days(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }

type fakeReader struct {
	times  map[string]time.Time
	merged []string
}

func (f fakeReader) Commits(_ context.Context, tips, _ []string, _ int) ([]git.Commit, error) {
	t, ok := f.times[tips[0]]
	if !ok {
		return nil, fmt.Errorf("no commit %s", tips[0])
	}
	return []git.Commit{{Hash: tips[0], Time: t, Subject: "work on " + tips[0]}}, nil
}

func (f fakeReader) Merged(context.Context, string) ([]string, error) { return f.merged, nil }

func find(t *testing.T, r fakeReader, snap git.Snapshot) map[string]leftover.Finding {
	t.Helper()
	got, err := leftover.Find(context.Background(), r, snap, now, leftover.DefaultAges)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]leftover.Finding{}
	for _, f := range got {
		if _, dup := out[f.Key]; dup {
			t.Fatalf("duplicate key %s", f.Key)
		}
		out[f.Key] = f
	}
	return out
}

func TestFindFlagsForgottenWork(t *testing.T) {
	snap := git.Snapshot{
		Path: "/r", Branch: "main", Head: "m1",
		Branches: []git.Branch{
			{Name: "main", Head: "m1", Upstream: "origin/main"},
			{Name: "old-spike", Head: "s1"},                                                     // never pushed, quiet for a week
			{Name: "fresh", Head: "f1"},                                                         // never pushed, but from today
			{Name: "ahead", Head: "a1", Upstream: "origin/ahead", UpstreamHead: "a0", Ahead: 2}, // unpushed commits, 3 days old
			{Name: "shipped", Head: "sh1", Upstream: "origin/shipped", UpstreamGone: true},
			{Name: "quiet", Head: "q1", Upstream: "origin/quiet", UpstreamHead: "q1"},
		},
		Worktrees: []git.Worktree{
			{Path: "/r", Head: "m1", Branch: "main"},
			{Path: "/wt/shipped", Head: "sh1", Branch: "shipped"},
			{Path: "/wt/quiet", Head: "q1", Branch: "quiet"},
			{Path: "/wt/gone", Head: "g1", Branch: "gone", Prunable: true},
		},
		Stashes: []git.Stash{
			{Ref: "stash@{0}", Message: "WIP on main: try", Time: days(2)},
			{Ref: "stash@{1}", Message: "WIP on main: old idea", Time: days(45)},
		},
	}
	r := fakeReader{
		times: map[string]time.Time{
			"m1": days(0), "s1": days(7), "f1": days(0), "a1": days(3), "sh1": days(1), "q1": days(20), "g1": days(1),
		},
		merged: []string{"main", "shipped"},
	}
	got := find(t, r, snap)

	want := map[string]string{
		"branch:old-spike":     leftover.KindUnpushed,
		"branch:ahead":         leftover.KindUnpushed,
		"worktree:/wt/shipped": leftover.KindMergedWorktree,
		"worktree:/wt/quiet":   leftover.KindStaleWorktree,
		"worktree:/wt/gone":    leftover.KindStaleWorktree,
	}
	for key, kind := range want {
		f, ok := got[key]
		if !ok {
			t.Errorf("missing %s; got %v", key, got)
			continue
		}
		if f.Kind != kind {
			t.Errorf("%s kind = %s, want %s", key, f.Kind, kind)
		}
	}
	var stash *leftover.Finding
	for k, f := range got {
		if f.Kind == leftover.KindOldStash {
			if stash != nil {
				t.Fatalf("two old stashes: %v", got)
			}
			f := f
			stash = &f
		} else if _, ok := want[k]; !ok {
			t.Errorf("unexpected %s %s", k, f.Kind)
		}
	}
	if stash == nil || stash.Subject != "WIP on main: old idea" || !stash.Since.Equal(days(45)) {
		t.Fatalf("old stash = %+v", stash)
	}
	if got["branch:ahead"].Subject != "2 commits not pushed" || got["branch:old-spike"].Subject != "never pushed" {
		t.Fatalf("subjects: %q %q", got["branch:ahead"].Subject, got["branch:old-spike"].Subject)
	}
	if f := got["worktree:/wt/quiet"]; f.Branch != "quiet" || f.Worktree != "/wt/quiet" || !f.Since.Equal(days(20)) {
		t.Fatalf("quiet worktree = %+v", f)
	}
}

func TestFindIsQuietForAHealthyRepo(t *testing.T) {
	snap := git.Snapshot{
		Path: "/r", Branch: "main", Head: "m1",
		Branches:  []git.Branch{{Name: "main", Head: "m1", Upstream: "origin/main", UpstreamHead: "m1"}},
		Worktrees: []git.Worktree{{Path: "/r", Head: "m1", Branch: "main"}},
	}
	if got := find(t, fakeReader{times: map[string]time.Time{"m1": days(90)}, merged: []string{"main"}}, snap); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestFindKeysStashesStably(t *testing.T) {
	old := git.Stash{Message: "WIP: idea", Time: days(40)}
	a := git.Snapshot{Path: "/r", Stashes: []git.Stash{{Ref: "stash@{0}", Message: old.Message, Time: old.Time}}}
	b := git.Snapshot{Path: "/r", Stashes: []git.Stash{{Ref: "stash@{0}", Message: "new", Time: days(0)}, {Ref: "stash@{1}", Message: old.Message, Time: old.Time}}}
	ka, kb := find(t, fakeReader{}, a), find(t, fakeReader{}, b)
	if len(ka) != 1 || len(kb) != 1 {
		t.Fatalf("a=%v b=%v", ka, kb)
	}
	for k := range ka {
		if _, ok := kb[k]; !ok {
			t.Fatalf("stash key changed when a new stash was pushed: %v vs %v", ka, kb)
		}
	}
}

func TestLabel(t *testing.T) {
	for _, k := range leftover.Kinds {
		if l, ok := leftover.Label(k); !ok || l == "" {
			t.Errorf("%s has no label", k)
		}
	}
	if _, ok := leftover.Label("commit"); ok {
		t.Error("commit labelled as a leftover")
	}
}

func TestTrunkIsMainMasterOrTrunkAndNeverAGuess(t *testing.T) {
	branches := func(names ...string) git.Snapshot {
		s := git.Snapshot{Branch: "feat/x"}
		for _, n := range names {
			s.Branches = append(s.Branches, git.Branch{Name: n, Head: n + "1"})
		}
		return s
	}
	for _, tc := range []struct {
		snap git.Snapshot
		want string
	}{
		{branches("feat/x", "master", "main"), "main"},
		{branches("feat/x", "trunk", "master"), "master"},
		{branches("feat/x", "trunk"), "trunk"},
		{branches("feat/x", "develop"), ""},
	} {
		if got := leftover.Trunk(tc.snap); got != tc.want {
			t.Errorf("Trunk(%v) = %q, want %q", tc.snap.Branches, got, tc.want)
		}
	}
}
