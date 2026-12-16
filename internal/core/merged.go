package core

import (
	"context"
	"errors"
	"slices"

	"github.com/oklog/ulid/v2"

	"herd/internal/board"
	"herd/internal/git"
	"herd/internal/item"
	"herd/internal/leftover"
	"herd/internal/lifecycle"
)

// longLived are branch names that are a line of work, not a piece of it.
// Herd never finishes a task because one of them is merged.
var longLived = []string{"main", "master", "trunk", "develop"}

// mergeCause is the Cause of item.finished.
const mergeCause = "merged"

// finishable are the states a merged branch may move to Done. It follows
// the lifecycle, so today only Moving qualifies: a task that never
// started, went cold, needs you or is parked waits for a person.
func finishable(s lifecycle.State) bool {
	return s != lifecycle.Parked && s.Column() != lifecycle.DoneColumn && lifecycle.CanTransition(s, lifecycle.Done)
}

// mergeRepoRead is one sweep's read of a repo, shared by its tasks.
type mergeRepoRead struct {
	r      RepoReader
	trunk  string
	heads  map[string]string // local branch name to head
	merged map[string]bool   // local branches contained in trunk
}

// finishMerged moves tasks whose branch is merged into their repo's main
// line to Done, as the plan's board says, and returns the ones it moved.
// Each move can be undone once, like a sweep, and Herd acts on a branch
// head once per task, so undoing (or reopening the task) is never
// overruled by the same merge. Repos are read with read-only git and only
// from local refs: nothing is fetched, so a merge on the remote alone
// isn't seen until the person pulls. A repo that can't be read is skipped.
//
// The rule for "merged": the task's branch
//   - exists as a local branch and isn't main, master, trunk or develop;
//   - is contained in the trunk (main, then master, then trunk; never a
//     guess from what is checked out);
//   - and its head is not on the trunk's first-parent line.
//
// The last part keeps a branch with no work of its own from counting: a
// branch just made from main, or one main has since moved past, is
// "merged" to git but sits on main's own line. A branch merged with a
// merge commit (git merge --no-ff, or a pull request's merge button)
// reaches main through the merge's second parent, so it counts. A branch
// that was fast-forwarded, squashed or rebased in isn't recognised; the
// person moves those tasks by hand. When the merge happened doesn't
// matter: merged before the task was linked still counts.
func (c *Core) finishMerged(ctx context.Context, entries []board.Entry) (map[ulid.ULID]bool, error) {
	done := map[ulid.ULID]bool{}
	if c.openRepo == nil || !c.counts(FromCommits) {
		return done, nil
	}
	repos := map[string]*mergeRepoRead{}
	for _, e := range entries {
		it := e.Item
		branch, repo := it.Links["branch"], c.repoOf(it)
		if it.Type != item.Task || !finishable(it.State) || branch == "" || repo == "" || slices.Contains(longLived, branch) {
			continue
		}
		rd, ok := repos[repo]
		if !ok {
			rd = c.readForMerges(ctx, repo)
			repos[repo] = rd
		}
		if rd == nil {
			continue
		}
		head, ok := rd.mergedHead(ctx, branch)
		if !ok {
			continue
		}
		if seen, err := c.state.FinishedByMerge(ctx, it.ID.String(), branch, head); err != nil || seen {
			if err != nil {
				return done, err
			}
			continue
		}
		finished, err := c.finish(ctx, it, repo, branch, head, rd.trunk)
		if err != nil {
			return done, err
		}
		if finished {
			done[it.ID] = true
		}
	}
	return done, nil
}

// readForMerges reads what finishMerged needs from a repo once per sweep,
// or nil when the repo can't be read or has no trunk.
func (c *Core) readForMerges(ctx context.Context, path string) *mergeRepoRead {
	r, err := c.openRepo(ctx, path)
	if err != nil {
		return nil
	}
	snap, err := r.Snapshot(ctx)
	if err != nil {
		return nil
	}
	trunk := leftover.Trunk(snap)
	if trunk == "" {
		return nil
	}
	names, err := r.Merged(ctx, trunk)
	if err != nil {
		return nil
	}
	rd := &mergeRepoRead{r: r, trunk: trunk, heads: localHeads(snap), merged: map[string]bool{}}
	for _, n := range names {
		rd.merged[n] = true
	}
	return rd
}

func localHeads(snap git.Snapshot) map[string]string {
	out := make(map[string]string, len(snap.Branches))
	for _, b := range snap.Branches {
		out[b.Name] = b.Head
	}
	return out
}

// mergedHead returns the branch's head when the branch counts as merged
// by the rule on finishMerged.
func (rd *mergeRepoRead) mergedHead(ctx context.Context, branch string) (string, bool) {
	head := rd.heads[branch]
	if head == "" || branch == rd.trunk || !rd.merged[branch] || head == rd.heads[rd.trunk] {
		return "", false
	}
	onTrunk, err := rd.r.OnFirstParent(ctx, rd.trunk, head)
	if err != nil || onTrunk {
		return "", false
	}
	return head, true
}

// finish moves one task to Done for a merged branch, remembers the move
// for Undo and the head so the merge is acted on once, and tells
// subscribers with item.finished. It reports false when the task changed
// underneath it.
func (c *Core) finish(ctx context.Context, task item.Item, repo, branch, head, trunk string) (bool, error) {
	from := task.State
	crumb := "merged into " + trunk
	ours, err := c.ownBreadcrumb(ctx, task.ID.String())
	if err != nil {
		return false, err
	}
	wrote := false
	finished, err := c.Update(ctx, task.ID.String(), func(i *item.Item) error {
		if i.State != from || i.Links["branch"] != branch {
			return errStayPut
		}
		i.State = lifecycle.Done
		if ours(i.Breadcrumb) {
			i.Breadcrumb, wrote = crumb, true
		}
		return nil
	})
	if errors.Is(err, errStayPut) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := c.clock.Now()
	id := finished.ID.String()
	if err := c.state.RecordMergeFinish(ctx, id, branch, head, now); err != nil {
		return true, err
	}
	if wrote {
		if err := c.state.SetAutoBreadcrumb(ctx, id, crumb, now); err != nil {
			return true, err
		}
	}
	if err := c.state.RecordAutoMove(ctx, id, from, lifecycle.Done, now); err != nil {
		return true, err
	}
	c.subs.publish(Event{Kind: ItemFinished, ID: finished.ID, Item: finished, From: from, Cause: mergeCause, Repo: repo, Branch: branch})
	return true, nil
}
