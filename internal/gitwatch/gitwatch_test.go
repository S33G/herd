package gitwatch_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/git"
	"herd/internal/gitwatch"
)

// fakeRepo is a repo whose state the test sets by hand.
type fakeRepo struct {
	snap    git.Snapshot
	commits map[string]git.Commit // hash -> commit
	parent  map[string]string     // hash -> parent hash
}

// Snapshot returns a copy, as git does: the test edits r.snap in place.
func (r *fakeRepo) Snapshot(context.Context) (git.Snapshot, error) {
	s := r.snap
	s.Branches = append([]git.Branch(nil), s.Branches...)
	s.Worktrees = append([]git.Worktree(nil), s.Worktrees...)
	return s, nil
}

// Commits walks first parents from each tip until it reaches an excluded hash.
func (r *fakeRepo) Commits(_ context.Context, tips, exclude []string, limit int) ([]git.Commit, error) {
	stop := map[string]bool{}
	for _, e := range exclude {
		for h := e; h != ""; h = r.parent[h] {
			stop[h] = true
		}
	}
	var out []git.Commit
	seen := map[string]bool{}
	for _, tip := range tips {
		for h := tip; h != "" && !stop[h] && !seen[h] && len(out) < limit; h = r.parent[h] {
			seen[h] = true
			out = append(out, r.commits[h])
		}
	}
	return out, nil
}

func (r *fakeRepo) add(hash, parent, subject string) {
	if r.commits == nil {
		r.commits, r.parent = map[string]git.Commit{}, map[string]string{}
	}
	r.commits[hash] = git.Commit{Hash: hash, Subject: subject, Time: time.Unix(1765000000, 0), Added: 2, Removed: 1, Trailers: map[string]string{}}
	r.parent[hash] = parent
}

func setup(t *testing.T) (*gitwatch.Watcher, *fakeRepo, *clock.Fake, *[]contract.Event) {
	t.Helper()
	repo := &fakeRepo{}
	repo.add("a1", "", "first")
	repo.snap = git.Snapshot{
		Path: "/code/r", Remote: "git@x:r.git", Branch: "main", Head: "a1",
		Branches:  []git.Branch{{Name: "main", Head: "a1", Upstream: "origin/main", UpstreamHead: "a1"}},
		Worktrees: []git.Worktree{{Path: "/code/r", Branch: "main", Head: "a1"}},
	}
	clk := clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	w := gitwatch.New(gitwatch.Options{
		Clock: clk,
		Repos: func() []string { return []string{"/code/r"} },
		Open: func(_ context.Context, path string) (gitwatch.Reader, error) {
			if path != "/code/r" {
				return nil, errors.New("no such repo")
			}
			return repo, nil
		},
	})
	var got []contract.Event
	return w, repo, clk, &got
}

func TestFirstLookIsABaseline(t *testing.T) {
	w, _, _, got := setup(t)
	w.Poll(t.Context(), func(e contract.Event) { *got = append(*got, e) })
	if len(*got) != 0 {
		t.Fatalf("baseline emitted %+v", *got)
	}
}

func TestNewCommitsBecomeCommitEvents(t *testing.T) {
	w, repo, _, got := setup(t)
	emit := func(e contract.Event) { *got = append(*got, e) }
	w.Poll(t.Context(), emit)
	repo.add("a2", "a1", "second")
	repo.add("a3", "a2", "third")
	repo.snap.Head = "a3"
	repo.snap.Branches[0].Head, repo.snap.Branches[0].Ahead = "a3", 2
	w.Poll(t.Context(), emit)
	if len(*got) != 2 {
		t.Fatalf("got %+v", *got)
	}
	e := (*got)[1]
	if e.Kind != contract.EventCommit || e.Commit != "a2" || e.Subject != "second" || e.Branch != "main" ||
		e.Repo != "/code/r" || e.Remote != "git@x:r.git" || e.Source != "git" || e.Added != 2 || e.Worktree != "" {
		t.Fatalf("event = %+v", e)
	}
	// Nothing changed: nothing more.
	w.Poll(t.Context(), emit)
	if len(*got) != 2 {
		t.Fatalf("a quiet poll emitted %+v", (*got)[2:])
	}
}

func TestNewBranchInAWorktree(t *testing.T) {
	w, repo, clk, got := setup(t)
	emit := func(e contract.Event) { *got = append(*got, e) }
	w.Poll(t.Context(), emit)
	clk.Advance(time.Minute)
	repo.add("b1", "a1", "start the api")
	repo.snap.Branches = append(repo.snap.Branches, git.Branch{Name: "feat/api", Head: "b1"})
	repo.snap.Worktrees = append(repo.snap.Worktrees, git.Worktree{Path: "/code/r-api", Branch: "feat/api", Head: "b1"})
	w.Poll(t.Context(), emit)
	if len(*got) != 2 {
		t.Fatalf("got %+v", *got)
	}
	if b := (*got)[0]; b.Kind != contract.EventBranchCreated || b.Branch != "feat/api" || !b.Time.Equal(clk.Now()) || b.Worktree != "/code/r-api" {
		t.Fatalf("branch event = %+v", b)
	}
	if c := (*got)[1]; c.Kind != contract.EventCommit || c.Commit != "b1" || c.Branch != "feat/api" || c.Worktree != "/code/r-api" {
		t.Fatalf("commit event = %+v", c)
	}
}

func TestAPushMovesTheUpstreamToOurCommits(t *testing.T) {
	w, repo, _, got := setup(t)
	emit := func(e contract.Event) { *got = append(*got, e) }
	repo.add("a2", "a1", "second")
	repo.snap.Head = "a2"
	repo.snap.Branches[0].Head, repo.snap.Branches[0].Ahead = "a2", 1
	w.Poll(t.Context(), emit) // baseline: one commit not yet pushed
	repo.snap.Branches[0].UpstreamHead, repo.snap.Branches[0].Ahead = "a2", 0
	w.Poll(t.Context(), emit)
	if len(*got) != 1 || (*got)[0].Kind != contract.EventPush || (*got)[0].Commit != "a2" || (*got)[0].Branch != "main" {
		t.Fatalf("got %+v", *got)
	}
}

func TestAFetchIsNotAPush(t *testing.T) {
	w, repo, _, got := setup(t)
	emit := func(e contract.Event) { *got = append(*got, e) }
	w.Poll(t.Context(), emit)
	repo.snap.Branches[0].UpstreamHead, repo.snap.Branches[0].Behind = "z9", 3
	w.Poll(t.Context(), emit)
	if len(*got) != 0 {
		t.Fatalf("fetch emitted %+v", *got)
	}
}

func TestFirstPushOfANewBranch(t *testing.T) {
	w, repo, _, got := setup(t)
	emit := func(e contract.Event) { *got = append(*got, e) }
	repo.add("b1", "a1", "work")
	repo.snap.Branches = append(repo.snap.Branches, git.Branch{Name: "feat", Head: "b1"})
	w.Poll(t.Context(), emit)
	repo.snap.Branches[1].Upstream, repo.snap.Branches[1].UpstreamHead = "origin/feat", "b1"
	w.Poll(t.Context(), emit)
	if len(*got) != 1 || (*got)[0].Kind != contract.EventPush || (*got)[0].Branch != "feat" {
		t.Fatalf("got %+v", *got)
	}
}

func TestStartPollsOnTheClockAndStops(t *testing.T) {
	w, repo, clk, _ := setup(t)
	events := make(chan contract.Event, 8)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Start(ctx, func(e contract.Event) { events <- e }) }()
	for clk.Waiters() == 0 {
		runtime.Gosched()
	}
	repo.add("a2", "a1", "second")
	repo.snap.Branches[0].Head = "a2"
	clk.Advance(gitwatch.DefaultInterval)
	if e := <-events; e.Commit != "a2" {
		t.Fatalf("got %+v", e)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
