package core

import (
	"context"
	"path/filepath"
	"slices"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/leftover"
	"herd/internal/lifecycle"
	"herd/internal/state"
)

// RecordLeftovers makes a repo's leftover loose ends (stale worktrees, old
// stashes, unpushed work) match what was just found there. New ones are
// announced; ones whose work has gone are removed.
//
// A loose end is work no task owns, so unpushed commits and quiet
// worktrees on a branch an open task links to are left out: they are that
// task's work in progress.
func (c *Core) RecordLeftovers(ctx context.Context, repo string, found []leftover.Finding) error {
	owned, err := c.ownedBranches(ctx, repo)
	if err != nil {
		return err
	}
	les := make([]state.LooseEnd, 0, len(found))
	for _, f := range found {
		if owned[f.Branch] && (f.Kind == leftover.KindUnpushed || f.Kind == leftover.KindStaleWorktree) {
			continue
		}
		les = append(les, state.LooseEnd{
			Kind: f.Kind, Key: f.Key, Repo: repo, Branch: f.Branch, Worktree: f.Worktree,
			Commit: f.Commit, Subject: f.Subject, At: f.Since,
		})
	}
	added, err := c.state.SyncLeftovers(ctx, repo, leftover.Kinds, les)
	if err != nil {
		return err
	}
	for _, id := range added {
		c.subs.publish(Event{Kind: LooseEndAdded, LooseEnd: id})
	}
	return nil
}

func isLeftover(kind string) bool { return slices.Contains(leftover.Kinds, kind) }

// ownedBranches are the branches of repo that open tasks link to.
func (c *Core) ownedBranches(ctx context.Context, repo string) (map[string]bool, error) {
	tasks, err := c.store.List(ctx, contract.Filter{Type: item.Task})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, t := range tasks {
		b := t.Links["branch"]
		if b == "" || t.State.Column() == lifecycle.DoneColumn {
			continue
		}
		if r := c.repoOf(t); r != "" && filepath.Clean(r) == filepath.Clean(repo) {
			out[b] = true
		}
	}
	return out, nil
}
