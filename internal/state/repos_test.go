package state_test

import (
	"slices"
	"testing"
	"time"
)

func TestFirstRepoSyncIsABaselineThenChangesAreReported(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	s, err := db.SyncRepos(ctx, []string{"/c/a", "/c/b"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !s.First || len(s.Added) != 0 || len(s.Removed) != 0 {
		t.Fatalf("first sync = %+v", s)
	}
	repos, _ := db.Repos(ctx)
	if len(repos) != 2 || !repos[0].Baseline || repos[0].Reviewed || !repos[0].FirstSeen.Equal(t0) {
		t.Fatalf("repos = %+v", repos)
	}

	s, _ = db.SyncRepos(ctx, []string{"/c/b", "/c/c"}, t0.Add(time.Hour))
	if s.First || !slices.Equal(s.Added, []string{"/c/c"}) || !slices.Equal(s.Removed, []string{"/c/a"}) {
		t.Fatalf("second sync = %+v", s)
	}
	repos, _ = db.Repos(ctx)
	paths := []string{}
	for _, r := range repos {
		paths = append(paths, r.Path)
	}
	if !slices.Equal(paths, []string{"/c/b", "/c/c"}) || repos[1].Baseline {
		t.Fatalf("repos = %+v", repos)
	}

	// A repo that comes back counts as new again.
	s, _ = db.SyncRepos(ctx, []string{"/c/a", "/c/b", "/c/c"}, t0.Add(2*time.Hour))
	if !slices.Equal(s.Added, []string{"/c/a"}) {
		t.Fatalf("returning repo = %+v", s)
	}
}

func TestAnEmptyFirstScanIsStillTheBaseline(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if s, _ := db.SyncRepos(ctx, nil, t0); !s.First {
		t.Fatal("first sync not marked first")
	}
	if s, _ := db.SyncRepos(ctx, []string{"/c/new"}, t0); s.First || len(s.Added) != 1 {
		t.Fatalf("second sync = %+v", s)
	}
}

func TestReviewingTheBaseline(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	_, _ = db.SyncRepos(ctx, []string{"/c/a"}, t0)
	if err := db.ReviewRepos(ctx); err != nil {
		t.Fatal(err)
	}
	if repos, _ := db.Repos(ctx); !repos[0].Reviewed {
		t.Fatalf("repos = %+v", repos)
	}
}
