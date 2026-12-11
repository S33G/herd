// Package graph builds the plan graph: each open task is one node, with
// its commits, sessions, hand-offs and notes folded in, who created it,
// and who else worked on it. Nodes are grouped by repo, and the notes
// under them are listed beside them. It is pure. See PG-1 in
// HERD-PLAN.md.
package graph

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/state"
)

// You names a person: the one using Herd.
const You = "you"

// noProject names the group of tasks with no repo.
const noProject = "No project"

// Filter picks plans by who created them.
type Filter string

// Filters.
const (
	Everyone Filter = ""
	People   Filter = "people"
	Tools    Filter = "tools"
)

// ParseFilter reads a filter; empty means everyone.
func ParseFilter(s string) (Filter, error) {
	switch f := Filter(s); f {
	case Everyone, People, Tools:
		return f, nil
	case "all", "both":
		return Everyone, nil
	}
	return "", fmt.Errorf("show plans made by people, tools or both, not %q", s)
}

// Node is one task with everything that happened to it.
type Node struct {
	ID        string   `json:"id"`
	ShortID   string   `json:"short_id"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Plan      bool     `json:"plan"` // it has a written plan
	Repo      string   `json:"repo,omitempty"`
	CreatedBy string   `json:"created_by"`          // You, or a tool's name
	WorkedOn  []string `json:"worked_on,omitempty"` // everyone else, sorted
	Commits   int      `json:"commits"`
	Sessions  int      `json:"sessions"`
	Handoffs  int      `json:"handoffs"`
	Notes     int      `json:"notes"`
	Tokens    int64    `json:"tokens,omitempty"`
}

// Repo is a group of nodes. Path is empty for tasks with no repo.
type Repo struct {
	Path  string   `json:"path"`
	Name  string   `json:"name"`
	Plans []string `json:"plans"` // node IDs
}

// Note is a note under one of the nodes.
type Note struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Parent string `json:"parent"`
	By     string `json:"by"`
}

// Graph is the whole picture.
type Graph struct {
	Repos []Repo `json:"repos"`
	Plans []Node `json:"plans"`
	Notes []Note `json:"notes"`
}

// creatorOf names who made an item from its author.
func creatorOf(author string) string {
	if t, ok := strings.CutPrefix(author, "tool:"); ok && t != "" {
		return t
	}
	return You
}

// Build makes the graph of open tasks (not done or dropped) that pass the
// filter.
func Build(items []item.Item, work []state.Work, f Filter) Graph {
	g := Graph{Repos: []Repo{}, Plans: []Node{}, Notes: []Note{}}
	nodes := map[string]*Node{}
	others := map[string]map[string]bool{}
	var order []string
	for _, it := range items {
		if it.Type != item.Task || it.State == lifecycle.Done || it.State == lifecycle.Dropped {
			continue
		}
		by := creatorOf(it.Author)
		if (f == People && by != You) || (f == Tools && by == You) {
			continue
		}
		id := it.ID.String()
		nodes[id] = &Node{
			ID: id, ShortID: it.ShortID(), Title: it.Title, State: string(it.State), Plan: it.IsPlan(),
			Repo: it.Links["repo"], CreatedBy: by,
		}
		others[id] = map[string]bool{}
		order = append(order, id)
	}
	for _, it := range items {
		n := nodes[it.Parent]
		if it.Type != item.Note || n == nil {
			continue
		}
		n.Notes++
		by := creatorOf(it.Author)
		others[it.Parent][by] = true
		g.Notes = append(g.Notes, Note{ID: it.ID.String(), Title: it.Title, Parent: it.Parent, By: by})
	}
	for _, w := range work {
		n := nodes[w.Item]
		if n == nil {
			continue
		}
		switch w.Kind {
		case "commit":
			n.Commits++
			others[w.Item][cmp.Or(w.Tool, You)] = true
		case "session":
			n.Sessions++
			n.Tokens += w.Tokens
			if w.Tool != "" {
				others[w.Item][w.Tool] = true
			}
		case "handoff":
			n.Handoffs++ // sent elsewhere; the target didn't work on it here
		default:
			if w.Tool != "" { // a tool's report about the item
				others[w.Item][w.Tool] = true
			}
		}
	}
	repos := map[string]*Repo{}
	for _, id := range order {
		n := nodes[id]
		delete(others[id], n.CreatedBy)
		n.WorkedOn = slices.Sorted(maps.Keys(others[id]))
		g.Plans = append(g.Plans, *n)
		r := repos[n.Repo]
		if r == nil {
			r = &Repo{Path: n.Repo, Name: noProject}
			if n.Repo != "" {
				r.Name = filepath.Base(n.Repo)
			}
			repos[n.Repo] = r
		}
		r.Plans = append(r.Plans, id)
	}
	for _, r := range repos {
		g.Repos = append(g.Repos, *r)
	}
	slices.SortFunc(g.Repos, func(a, b Repo) int {
		if (a.Path == "") != (b.Path == "") {
			if a.Path == "" {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Path, b.Path)
	})
	return g
}
