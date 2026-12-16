package linker_test

import (
	"testing"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/linker"
)

func task(title string, st lifecycle.State, links map[string]string) item.Item {
	return item.Item{ID: ulid.Make(), Type: item.Task, Title: title, State: st, Links: links}
}

func TestRulesApplyInOrder(t *testing.T) {
	const repo = "/code/gantry-ops"
	trailer := task("trailer target", lifecycle.Planned, nil)
	branchLinked := task("branch linked", lifecycle.Captured, map[string]string{"repo": repo, "branch": "feat/api"})
	named := task("API skeleton", lifecycle.Planned, nil)
	inWorktree := task("worktree task", lifecycle.Planned, map[string]string{"worktree": "/code/gantry-ops-wt"})
	focus := task("the one in doing", lifecycle.Moving, map[string]string{"repo": repo})
	otherRepo := task("other repo doing", lifecycle.Moving, map[string]string{"repo": "/code/other"})
	note := item.Item{ID: ulid.Make(), Type: item.Note, Title: "a note", Links: map[string]string{"repo": repo, "branch": "feat/api"}}
	tasks := []item.Item{trailer, branchLinked, named, inWorktree, focus, otherRepo, note}

	cases := []struct {
		name string
		ev   contract.Event
		want item.Item
		rule linker.Rule
	}{
		{"trailer by short id", contract.Event{Repo: repo, Branch: "feat/api", Trailers: map[string]string{"Herd": trailer.ShortID()}}, trailer, linker.Trailer},
		{"trailer beats branch link", contract.Event{Repo: repo, Branch: "feat/api", Trailers: map[string]string{"herd": trailer.ID.String()}}, trailer, linker.Trailer},
		{"branch link", contract.Event{Repo: repo, Branch: "feat/api"}, branchLinked, linker.BranchLink},
		{"branch named after short id", contract.Event{Repo: repo, Branch: "spike-" + named.ShortID()}, named, linker.BranchName},
		{"branch named after slug", contract.Event{Repo: repo, Branch: "api-skeleton"}, named, linker.BranchName},
		{"worktree", contract.Event{Repo: repo, Branch: "x", Worktree: "/code/gantry-ops-wt"}, inWorktree, linker.Worktree},
		{"path inside a linked worktree", contract.Event{Path: "/code/gantry-ops-wt/main.go"}, inWorktree, linker.Worktree},
		{"repo focus", contract.Event{Repo: repo, Branch: "fix/typo"}, focus, linker.RepoFocus},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, rule, ok := linker.Link(tc.ev, tasks)
			if !ok || got.ID != tc.want.ID || rule != tc.rule {
				t.Fatalf("got %q by %s (ok=%v), want %q by %s", got.Title, rule, ok, tc.want.Title, tc.rule)
			}
		})
	}
}

func TestNoMatchIsALooseEnd(t *testing.T) {
	a := task("a", lifecycle.Moving, map[string]string{"repo": "/r"})
	b := task("b", lifecycle.Moving, map[string]string{"repo": "/r"})
	// Two tasks in Doing for the repo: no focus, so no guess.
	if _, _, ok := linker.Link(contract.Event{Repo: "/r", Branch: "main"}, []item.Item{a, b}); ok {
		t.Fatal("guessed between two Doing tasks")
	}
	if _, _, ok := linker.Link(contract.Event{Repo: "/elsewhere", Branch: "main"}, []item.Item{a}); ok {
		t.Fatal("linked to a task in another repo")
	}
}

func TestDoneAndDroppedTasksDontCatchNewWork(t *testing.T) {
	done := task("done one", lifecycle.Done, map[string]string{"repo": "/r", "branch": "feat/x"})
	if _, _, ok := linker.Link(contract.Event{Repo: "/r", Branch: "feat/x"}, []item.Item{done}); ok {
		t.Fatal("work linked to a done task by branch")
	}
	// An explicit trailer still wins: the person said so.
	if got, _, ok := linker.Link(contract.Event{Trailers: map[string]string{"Herd": done.ShortID()}}, []item.Item{done}); !ok || got.ID != done.ID {
		t.Fatal("explicit trailer to a done task ignored")
	}
}

func TestShortSlugsDontMatchByAccident(t *testing.T) {
	tiny := task("x", lifecycle.Planned, nil)
	if _, _, ok := linker.Link(contract.Event{Repo: "/r", Branch: "fix-x-thing"}, []item.Item{tiny}); ok {
		t.Fatal("one-letter slug matched a branch")
	}
}

func TestRepoFocusSkipsATaskOnAnotherBranch(t *testing.T) {
	const repo = "/code/r"
	onBranch := task("ops api", lifecycle.Moving, map[string]string{"repo": repo, "branch": "feat/ops-api"})
	if got, rule, ok := linker.Link(contract.Event{Repo: repo, Branch: "feat/other"}, []item.Item{onBranch}); ok {
		t.Fatalf("linked %q by %s", got.Title, rule)
	}
	// Work with no branch, such as a save, still goes to it.
	if _, rule, ok := linker.Link(contract.Event{Repo: repo}, []item.Item{onBranch}); !ok || rule != linker.RepoFocus {
		t.Fatalf("no-branch event: %v %v", rule, ok)
	}
}

func TestATaskInARepoFolderBelongsToThatRepo(t *testing.T) {
	const repo = "/code/gantry"
	onBranch := task("on a branch", lifecycle.Captured, map[string]string{"branch": "feat/api"})
	focus := task("the one in doing", lifecycle.Moving, nil)
	repoOf := func(it item.Item) string {
		if it.Links["repo"] != "" {
			return it.Links["repo"]
		}
		return repo // both live in /code/gantry/.herd/plans
	}
	tasks := []item.Item{onBranch, focus}
	if got, rule, ok := linker.LinkWith(contract.Event{Repo: repo, Branch: "feat/api"}, tasks, repoOf); !ok || got.ID != onBranch.ID || rule != linker.BranchLink {
		t.Fatalf("branch link: %q by %s (%v)", got.Title, rule, ok)
	}
	if got, rule, ok := linker.LinkWith(contract.Event{Repo: repo, Branch: "fix/typo"}, tasks, repoOf); !ok || got.ID != focus.ID || rule != linker.RepoFocus {
		t.Fatalf("repo focus: %q by %s (%v)", got.Title, rule, ok)
	}
	if _, _, ok := linker.LinkWith(contract.Event{Repo: "/code/other", Branch: "feat/api"}, tasks, repoOf); ok {
		t.Fatal("linked work in another repo")
	}
	if _, _, ok := linker.Link(contract.Event{Repo: repo, Branch: "feat/api"}, tasks); ok {
		t.Fatal("Link alone should only know the repo link")
	}
}
