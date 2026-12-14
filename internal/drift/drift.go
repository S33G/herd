// Package drift finds the same repo on more than one of your machines, and
// whether those copies have drifted apart. Each machine reports its repos'
// branch heads, recent commits and unpushed work over the mesh; Find
// compares the reports. Pure: it never touches a repo.
package drift

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
)

// Recent is how many commits back a report lists per branch. A copy
// further behind than that shows as diverged.
const Recent = 200

// Report is one machine's repos as it last saw them.
type Report struct {
	Machine string    `json:"machine"`
	At      time.Time `json:"at"`
	Repos   []Repo    `json:"repos"`
}

// Repo is one checkout on a machine.
type Repo struct {
	Remote   string   `json:"remote,omitempty"`
	Path     string   `json:"path"`
	Branches []Branch `json:"branches,omitempty"`
}

// Branch is a local branch: its head, how many commits are on no remote,
// and its recent commits, newest first.
type Branch struct {
	Name     string   `json:"name"`
	Head     string   `json:"head"`
	Unpushed int      `json:"unpushed,omitempty"`
	Recent   []string `json:"recent,omitempty"`
}

// States of a repo found on several machines.
const (
	Level    = "level"    // every shared branch at the same commit
	Ahead    = "ahead"    // some copies behind, nothing to reconcile
	Diverged = "diverged" // copies with commits the others lack, both ways
)

// Options says which warnings are wanted.
type Options struct {
	Duplicates bool // the same repo on several machines, even in sync (DR-1)
	Divergence bool // copies that have drifted apart (XM-1)
}

// Warning is one repo found on more than one machine.
type Warning struct {
	Key      string        `json:"key"`
	Name     string        `json:"name"`
	State    string        `json:"state"`
	Leader   string        `json:"leader,omitempty"` // the one machine ahead, if there is one
	Summary  string        `json:"summary"`
	Copies   []Copy        `json:"copies"`
	Branches []BranchDrift `json:"branches,omitempty"`
}

// Copy is the repo on one machine.
type Copy struct {
	Machine  string    `json:"machine"`
	Path     string    `json:"path"`
	Unpushed int       `json:"unpushed,omitempty"`
	At       time.Time `json:"at,omitzero"` // when that machine reported
}

// BranchDrift is a branch whose copies differ.
type BranchDrift struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Ahead    []string `json:"ahead,omitempty"`  // machines at the newest commit
	Behind   []string `json:"behind,omitempty"` // machines missing some of it
	By       int      `json:"by,omitempty"`     // commits the furthest behind is missing
	Unpushed int      `json:"unpushed,omitempty"`
}

// Key names a repo across machines: its remote URL without scheme, user,
// port or .git, or its path when it has no remote.
func Key(remote, p string) string {
	r := strings.TrimSpace(remote)
	if r == "" {
		return "path:" + p
	}
	if local, ok := strings.CutPrefix(r, "file://"); ok || strings.HasPrefix(r, "/") {
		if !ok {
			local = r
		}
		return "file:" + strings.TrimSuffix(path.Clean(local), ".git")
	}
	if !strings.Contains(r, "://") {
		// scp-like: git@host:owner/repo.git
		if at := strings.Index(r, "@"); at >= 0 {
			r = r[at+1:]
		}
		r = "ssh://" + strings.Replace(r, ":", "/", 1)
	}
	host, rest := r, ""
	if u, err := url.Parse(r); err == nil && u.Host != "" {
		host, rest = u.Hostname(), u.Path
	}
	rest = strings.TrimSuffix(strings.Trim(rest, "/"), ".git")
	return strings.ToLower(host) + "/" + rest
}

type seen struct {
	machine string
	at      time.Time
	repo    Repo
}

// Find compares the reports and returns a warning per repo found on more
// than one machine, as opts asks, sorted by name.
func Find(reports []Report, opts Options) []Warning {
	groups := map[string][]seen{}
	for _, rep := range reports {
		for _, r := range rep.Repos {
			k := Key(r.Remote, r.Path)
			if !slices.ContainsFunc(groups[k], func(s seen) bool { return s.machine == rep.Machine }) {
				groups[k] = append(groups[k], seen{rep.Machine, rep.At, r})
			}
		}
	}
	var out []Warning
	for k, g := range groups {
		if len(g) < 2 {
			continue
		}
		w := compare(k, g)
		if (w.State == Level && opts.Duplicates) || (w.State != Level && (opts.Divergence || opts.Duplicates)) {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func compare(key string, g []seen) Warning {
	sort.Slice(g, func(i, j int) bool { return g[i].machine < g[j].machine })
	_, name, _ := strings.Cut(key, ":")
	if !strings.HasPrefix(key, "path:") && !strings.HasPrefix(key, "file:") {
		name = key
	}
	w := Warning{Key: key, Name: path.Base(name), State: Level}
	byName := map[string]map[string]Branch{}
	for _, s := range g {
		c := Copy{Machine: s.machine, Path: s.repo.Path, At: s.at}
		for _, b := range s.repo.Branches {
			c.Unpushed += b.Unpushed
			if byName[b.Name] == nil {
				byName[b.Name] = map[string]Branch{}
			}
			byName[b.Name][s.machine] = b
		}
		w.Copies = append(w.Copies, c)
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	leaders := map[string]bool{}
	for _, n := range names {
		if len(byName[n]) < 2 {
			continue // on one machine only: local work, not drift
		}
		bd, ok := compareBranch(n, byName[n])
		if !ok {
			continue
		}
		w.Branches = append(w.Branches, bd)
		switch {
		case bd.State == Diverged:
			w.State = Diverged
		case w.State == Level:
			w.State = Ahead
		}
		for _, m := range bd.Ahead {
			leaders[m] = true
		}
	}
	if w.State == Ahead && len(leaders) == 1 {
		for m := range leaders {
			w.Leader = m
		}
	}
	w.Summary = summary(w)
	return w
}

// compareBranch reports how a branch's copies stand; ok is false when they
// all point at the same commit.
func compareBranch(name string, copies map[string]Branch) (BranchDrift, bool) {
	machines := make([]string, 0, len(copies))
	for m := range copies {
		machines = append(machines, m)
	}
	sort.Strings(machines)
	heads := map[string]bool{}
	for _, m := range machines {
		heads[copies[m].Head] = true
	}
	if len(heads) == 1 {
		return BranchDrift{}, false
	}
	// A leader's recent history holds every other copy's head.
	bd := BranchDrift{Name: name, State: Diverged}
	for _, m := range machines {
		all := true
		for h := range heads {
			if !slices.Contains(copies[m].Recent, h) {
				all = false
				break
			}
		}
		if all {
			bd.Ahead = append(bd.Ahead, m)
			bd.Unpushed = max(bd.Unpushed, copies[m].Unpushed)
		}
	}
	if len(bd.Ahead) == 0 {
		bd.Behind = machines
		for _, m := range machines {
			bd.Unpushed = max(bd.Unpushed, copies[m].Unpushed)
		}
		return bd, true
	}
	bd.State = Ahead
	lead := copies[bd.Ahead[0]].Recent
	for _, m := range machines {
		if slices.Contains(bd.Ahead, m) {
			continue
		}
		bd.Behind = append(bd.Behind, m)
		bd.By = max(bd.By, slices.Index(lead, copies[m].Head))
	}
	return bd, true
}

func summary(w Warning) string {
	if w.State == Level {
		return "Duplicate, in sync"
	}
	var parts []string
	for _, b := range w.Branches {
		if b.State == Diverged {
			parts = append(parts, fmt.Sprintf("diverged on %s between %s", b.Name, and(b.Behind)))
			continue
		}
		s := fmt.Sprintf("%s ahead by %s", and(b.Ahead), plural(b.By, "commit"))
		if b.Unpushed > 0 {
			s += fmt.Sprintf(" (%d unpushed)", b.Unpushed)
		}
		parts = append(parts, s+fmt.Sprintf(" on %s, %s behind", b.Name, and(b.Behind)))
	}
	return strings.Join(parts, "; ")
}

func and(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
