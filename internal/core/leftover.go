package core

import (
	"context"
	"slices"

	"herd/internal/leftover"
	"herd/internal/state"
)

// RecordLeftovers makes a repo's leftover loose ends (stale worktrees, old
// stashes, unpushed work) match what was just found there. New ones are
// announced; ones whose work has gone are removed.
func (c *Core) RecordLeftovers(ctx context.Context, repo string, found []leftover.Finding) error {
	les := make([]state.LooseEnd, 0, len(found))
	for _, f := range found {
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
