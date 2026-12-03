package git

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// parseRefs reads for-each-ref output over refs/heads and refs/remotes.
func parseRefs(out string) []Branch {
	remotes := map[string]string{}
	var branches []Branch
	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) < 4 {
			continue
		}
		switch {
		case strings.HasPrefix(f[0], "refs/remotes/"):
			remotes[f[0]] = f[1]
		case strings.HasPrefix(f[0], "refs/heads/"):
			b := Branch{Name: strings.TrimPrefix(f[0], "refs/heads/"), Head: f[1], Upstream: f[2]}
			if f[3] == "gone" {
				b.UpstreamGone = true
			}
			for part := range strings.SplitSeq(f[3], ", ") {
				if n, ok := strings.CutPrefix(part, "ahead "); ok {
					b.Ahead, _ = strconv.Atoi(n)
				}
				if n, ok := strings.CutPrefix(part, "behind "); ok {
					b.Behind, _ = strconv.Atoi(n)
				}
			}
			branches = append(branches, b)
		}
	}
	for i, b := range branches {
		if b.Upstream == "" {
			continue
		}
		branches[i].UpstreamHead = remotes[b.Upstream]
		branches[i].Upstream = strings.TrimPrefix(b.Upstream, "refs/remotes/")
	}
	return branches
}

// parseWorktrees reads `git worktree list --porcelain`.
func parseWorktrees(out string) []Worktree {
	var wts []Worktree
	for block := range strings.SplitSeq(strings.TrimSpace(out), "\n\n") {
		var w Worktree
		for line := range strings.SplitSeq(block, "\n") {
			key, val, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				w.Path = filepath.FromSlash(val)
			case "HEAD":
				w.Head = val
			case "branch":
				w.Branch = strings.TrimPrefix(val, "refs/heads/")
			case "detached":
				w.Detached = true
			case "locked":
				w.Locked = true
			case "prunable":
				w.Prunable = true
			}
		}
		if w.Path != "" {
			wts = append(wts, w)
		}
	}
	return wts
}

// parseStashes reads `git stash list --format=%gd%x00%ct%x00%gs`.
func parseStashes(out string) []Stash {
	var ss []Stash
	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		f := strings.SplitN(line, "\x00", 3)
		if len(f) < 3 {
			continue
		}
		ss = append(ss, Stash{Ref: f[0], Time: unix(f[1]), Message: f[2]})
	}
	return ss
}

// parseLog reads the log format Commits asks for: one record per commit,
// started by \x1e, header fields split by \x00, then --numstat lines.
func parseLog(out string) []Commit {
	var cs []Commit
	for rec := range strings.SplitSeq(out, "\x1e") {
		f := strings.SplitN(rec, "\x00", 6)
		if len(f) < 6 {
			continue
		}
		c := Commit{Hash: f[0], Time: unix(f[1]), Author: f[2], Subject: f[3], Trailers: map[string]string{}}
		for line := range strings.SplitSeq(f[4], "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && k != "" {
				c.Trailers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		for line := range strings.SplitSeq(f[5], "\n") {
			n := strings.SplitN(line, "\t", 3)
			if len(n) < 3 {
				continue
			}
			a, _ := strconv.Atoi(n[0]) // "-" for binary files counts as 0
			r, _ := strconv.Atoi(n[1])
			c.Added += a
			c.Removed += r
		}
		cs = append(cs, c)
	}
	return cs
}

func unix(s string) time.Time {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(n, 0)
}

// parseStatus reads `git status --porcelain=v1 -z`. A rename's old name
// follows it and is skipped.
func parseStatus(out string) []Change {
	var cs []Change
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		code := strings.TrimSpace(f[:2])
		if code == "??" {
			code = "?"
		}
		if len(code) > 1 {
			code = code[:1]
		}
		cs = append(cs, Change{Code: code, Path: f[3:]})
		if f[0] == 'R' || f[0] == 'C' {
			i++ // the old name
		}
	}
	return cs
}
