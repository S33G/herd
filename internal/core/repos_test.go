package core_test

import (
	"slices"
	"testing"

	"herd/internal/core"
)

func TestDiscoveryBaselineThenNewAndRemovedRepos(t *testing.T) {
	found := []string{"/c/a", "/c/b"}
	r := newRigWith(t, func(o *core.Options) {
		o.FindRepos = func() ([]string, error) { return found, nil }
	})
	ctx := t.Context()
	events := r.core.Subscribe(ctx)

	s, err := r.core.DiscoverRepos(ctx)
	if err != nil || !s.First {
		t.Fatalf("first: %+v, %v", s, err)
	}
	found = []string{"/c/b", "/c/c"}
	// Rescan looks for repos too.
	if err := r.core.Rescan(ctx); err != nil {
		t.Fatal(err)
	}
	var kinds []core.EventKind
	for range 2 {
		ev := <-events
		kinds = append(kinds, ev.Kind)
	}
	if !slices.Contains(kinds, core.RepoAdded) || !slices.Contains(kinds, core.RepoRemoved) {
		t.Fatalf("events = %v", kinds)
	}
	repos, _ := r.core.Repos(ctx)
	if len(repos) != 2 || repos[1].Path != "/c/c" || repos[1].Baseline {
		t.Fatalf("repos = %+v", repos)
	}
	if err := r.core.ReviewRepos(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutDiscoveryThereIsNothingToFind(t *testing.T) {
	r := newRig(t)
	if s, err := r.core.DiscoverRepos(t.Context()); err != nil || s.First || len(s.Added) != 0 {
		t.Fatalf("got %+v, %v", s, err)
	}
}
