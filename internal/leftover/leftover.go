// Package leftover finds work left lying around in a repo: linked
// worktrees nobody has touched or whose branch is merged, old stashes and
// commits that were never pushed. It only reads; it never deletes, prunes
// or pushes anything.
package leftover

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"herd/internal/git"
)

// The kinds of leftover. They are also the kinds of the loose ends Herd
// records for them.
const (
	KindStaleWorktree  = "stale_worktree"
	KindMergedWorktree = "merged_worktree"
	KindOldStash       = "old_stash"
	KindUnpushed       = "unpushed"
)

// Kinds lists every leftover kind.
var Kinds = []string{KindStaleWorktree, KindMergedWorktree, KindOldStash, KindUnpushed}

// Ages say how long work may sit before it counts as left over.
type Ages struct {
	Worktree time.Duration // a linked worktree with no new commits
	Stash    time.Duration // a stash
	Unpushed time.Duration // a branch with commits not on its remote
}

// DefaultAges are used for any age left at zero.
var DefaultAges = Ages{Worktree: 14 * 24 * time.Hour, Stash: 30 * 24 * time.Hour, Unpushed: 2 * 24 * time.Hour}

// Reader is what Find needs from a repo. *git.Repo is one.
type Reader interface {
	Commits(ctx context.Context, tips, exclude []string, limit int) ([]git.Commit, error)
	Merged(ctx context.Context, into string) ([]string, error)
}

// Finding is one piece of left-over work.
type Finding struct {
	Kind     string
	Key      string // stable while the work is there, e.g. "worktree:/path"
	Branch   string
	Worktree string
	Commit   string
	Subject  string
	Since    time.Time // when the work was last touched
}

// Find looks at a snapshot and reports what has been left over as of now.
func Find(ctx context.Context, r Reader, snap git.Snapshot, now time.Time, ages Ages) ([]Finding, error) {
	ages = ages.withDefaults()
	f := finder{ctx: ctx, r: r, times: map[string]time.Time{}}
	main := mainBranch(snap)
	merged := map[string]bool{}
	if main != "" {
		names, err := r.Merged(ctx, main)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			merged[n] = true
		}
	}
	branches := map[string]git.Branch{}
	for _, b := range snap.Branches {
		branches[b.Name] = b
	}

	var out []Finding
	flagged := map[string]bool{} // branches already reported through their worktree
	for _, wt := range snap.Worktrees {
		if wt.Path == snap.Path {
			continue // the main worktree is the repo itself
		}
		key := "worktree:" + wt.Path
		base := Finding{Key: key, Branch: wt.Branch, Worktree: wt.Path, Commit: wt.Head}
		switch {
		case wt.Prunable:
			base.Kind, base.Subject, base.Since = KindStaleWorktree, "worktree folder is gone", now
		case wt.Branch != "" && wt.Branch != main && (merged[wt.Branch] || branches[wt.Branch].UpstreamGone):
			when, err := f.headTime(wt.Head)
			if err != nil {
				return nil, err
			}
			base.Kind, base.Subject, base.Since = KindMergedWorktree, "branch "+wt.Branch+" is merged", when
		default:
			when, err := f.headTime(wt.Head)
			if err != nil {
				return nil, err
			}
			if now.Sub(when) < ages.Worktree {
				continue
			}
			base.Kind, base.Subject, base.Since = KindStaleWorktree, "no commits for "+daysAgo(now, when), when
		}
		flagged[wt.Branch] = true
		out = append(out, base)
	}

	for _, st := range snap.Stashes {
		if now.Sub(st.Time) < ages.Stash {
			continue
		}
		out = append(out, Finding{
			Kind: KindOldStash, Key: "stash:" + strconv.FormatInt(st.Time.Unix(), 10) + ":" + st.Message,
			Subject: st.Message, Since: st.Time,
		})
	}

	for _, b := range snap.Branches {
		if b.Name == main || merged[b.Name] || flagged[b.Name] || b.Head == "" {
			continue
		}
		var subject string
		switch {
		case b.Upstream == "" || b.UpstreamGone:
			subject = "never pushed"
		case b.Ahead > 0:
			subject = plural(b.Ahead, "commit") + " not pushed"
		default:
			continue
		}
		when, err := f.headTime(b.Head)
		if err != nil {
			return nil, err
		}
		if now.Sub(when) < ages.Unpushed {
			continue
		}
		out = append(out, Finding{Kind: KindUnpushed, Key: "branch:" + b.Name, Branch: b.Name, Commit: b.Head, Subject: subject, Since: when})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (a Ages) withDefaults() Ages {
	if a.Worktree <= 0 {
		a.Worktree = DefaultAges.Worktree
	}
	if a.Stash <= 0 {
		a.Stash = DefaultAges.Stash
	}
	if a.Unpushed <= 0 {
		a.Unpushed = DefaultAges.Unpushed
	}
	return a
}

// trunkNames are the local branch names Herd treats as a repo's main line,
// most preferred first.
var trunkNames = []string{"main", "master", "trunk"}

// Trunk is the repo's main line: the first local branch named main,
// master or trunk, in that order, or "" when it has none. Unlike the
// guess leftovers use, it never falls back to whatever is checked out.
func Trunk(snap git.Snapshot) string {
	for _, want := range trunkNames {
		for _, b := range snap.Branches {
			if b.Name == want {
				return want
			}
		}
	}
	return ""
}

// mainBranch guesses the branch work is merged into.
func mainBranch(snap git.Snapshot) string {
	if t := Trunk(snap); t != "" {
		return t
	}
	return snap.Branch
}

type finder struct {
	ctx   context.Context
	r     Reader
	times map[string]time.Time
}

// headTime is when a commit was made, read once per commit.
func (f *finder) headTime(hash string) (time.Time, error) {
	if t, ok := f.times[hash]; ok {
		return t, nil
	}
	cs, err := f.r.Commits(f.ctx, []string{hash}, nil, 1)
	if err != nil {
		return time.Time{}, err
	}
	if len(cs) == 0 {
		return time.Time{}, fmt.Errorf("leftover: no commit %s", hash)
	}
	f.times[hash] = cs[0].Time
	return cs[0].Time, nil
}

func daysAgo(now, then time.Time) string {
	return plural(int(now.Sub(then).Hours()/24), "day")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

// Label is a short human name for a leftover kind, such as "old stash".
// It reports false for kinds that aren't leftovers.
func Label(kind string) (string, bool) {
	switch kind {
	case KindStaleWorktree:
		return "stale worktree", true
	case KindMergedWorktree:
		return "merged worktree", true
	case KindOldStash:
		return "old stash", true
	case KindUnpushed:
		return "unpushed", true
	}
	return "", false
}
