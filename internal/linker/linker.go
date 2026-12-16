// Package linker attaches events (commits, pushes, saves, AI sessions) to
// tasks, by the rules in "Linking work to items" in HERD-PLAN.md. The
// first rule that matches wins; no match makes a loose end.
package linker

import (
	"path/filepath"
	"strings"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Rule is the rule that made a link.
type Rule string

// The rules, in the order they are tried.
const (
	Trailer    Rule = "trailer"     // a "Herd: <id>" commit trailer
	BranchLink Rule = "branch_link" // the task names the repo and branch
	BranchName Rule = "branch_name" // the branch name holds the task's short id or slug
	Worktree   Rule = "worktree"    // the event is in a worktree or folder the task links
	RepoFocus  Rule = "repo_focus"  // the repo has exactly one task in Doing, not on another branch
)

// minSlug stops tiny slugs such as "x" matching any branch with that word.
const minSlug = 6

// Link finds the task an event belongs to, taking a task's repo from its
// repo link.
func Link(ev contract.Event, tasks []item.Item) (item.Item, Rule, bool) {
	return LinkWith(ev, tasks, nil)
}

// LinkWith is Link with repoOf saying which repo a task belongs to, for
// tasks that live in a repo's .herd folder without a repo link. Nil
// means the repo link only.
func LinkWith(ev contract.Event, tasks []item.Item, repoOf func(item.Item) string) (item.Item, Rule, bool) {
	if repoOf == nil {
		repoOf = func(t item.Item) string { return t.Links["repo"] }
	}
	var open []item.Item
	for _, t := range tasks {
		if t.Type != item.Task {
			continue
		}
		if ref := trailer(ev); ref != "" && matchesRef(t, ref) {
			return t, Trailer, true
		}
		if t.State.Column() != lifecycle.DoneColumn {
			open = append(open, t)
		}
	}
	for _, t := range open {
		if ev.Branch != "" && t.Links["branch"] == ev.Branch && samePath(repoOf(t), ev.Repo) {
			return t, BranchLink, true
		}
	}
	if ev.Branch != "" {
		b := strings.ToLower(ev.Branch)
		for _, t := range open {
			slug := item.Slug(t.Title)
			if strings.Contains(b, t.ShortID()) || (len(slug) >= minSlug && strings.Contains(b, slug)) {
				return t, BranchName, true
			}
		}
	}
	for _, t := range open {
		wt := t.Links["worktree"]
		if wt == "" {
			continue
		}
		if samePath(wt, ev.Worktree) || (ev.Path != "" && within(ev.Path, wt)) {
			return t, Worktree, true
		}
	}
	if ev.Repo != "" {
		var doing []item.Item
		for _, t := range open {
			if t.State.Column() == lifecycle.Doing && samePath(repoOf(t), ev.Repo) &&
				(ev.Branch == "" || t.Links["branch"] == "" || t.Links["branch"] == ev.Branch) {
				doing = append(doing, t)
			}
		}
		if len(doing) == 1 {
			return doing[0], RepoFocus, true
		}
	}
	return item.Item{}, "", false
}

func trailer(ev contract.Event) string {
	for k, v := range ev.Trailers {
		if strings.EqualFold(k, "herd") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func matchesRef(t item.Item, ref string) bool {
	ref = strings.ToUpper(ref)
	return len(ref) >= 4 && strings.HasSuffix(t.ID.String(), ref)
}

func samePath(a, b string) bool {
	return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
