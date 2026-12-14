// Package recap builds the Friday recap: a calm look back over a week
// that leads with wins, counts parked and dropped plans as good outcomes,
// and groups what moved by project, day or AI tool. It reads the work and
// move logs Herd keeps and writes nothing; it is pure.
package recap

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"herd/internal/item"
	"herd/internal/state"
)

// By is how the recap's rows are grouped.
type By string

// Groupings.
const (
	ByProject By = "project"
	ByDay     By = "day"
	ByTool    By = "tool"
)

// ParseBy reads a grouping; empty means by project.
func ParseBy(s string) (By, error) {
	switch By(s) {
	case "", ByProject:
		return ByProject, nil
	case ByDay, ByTool:
		return By(s), nil
	}
	return "", fmt.Errorf("group the recap by project, day or tool, not %q", s)
}

// noProject names the row for work with no repo.
const noProject = "No project"

// Input is what the recap is built from.
type Input struct {
	From, To  time.Time // the week, [From, To)
	Location  *time.Location
	Items     []item.Item // to name the tasks in the logs
	Moves     []state.Move
	Work      []state.Work
	LooseEnds int // loose ends found in the week
}

// Row is one group's numbers.
type Row struct {
	Name    string `json:"name"`
	Moved   int    `json:"moved"` // tasks that changed state
	Done    int    `json:"done"`
	Tokens  int64  `json:"tokens"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// Report is the built recap.
type Report struct {
	From      time.Time `json:"from"`
	By        By        `json:"by"`
	Wins      []string  `json:"wins"`   // tasks done, in order
	LetGo     []string  `json:"let_go"` // parked or dropped on purpose
	WentCold  []string  `json:"went_cold"`
	Rows      []Row     `json:"rows"`
	Total     Row       `json:"total"`
	LooseEnds int       `json:"loose_ends"`
	// AcrossMachines are repos on more than one machine that drifted
	// apart, as the mesh last saw them. Filled in by the caller.
	AcrossMachines []string `json:"across_machines,omitempty"`
}

type group struct {
	row   Row
	moved map[string]bool
	done  map[string]bool
	first time.Time
}

// Build makes the recap for a week, grouped by.
func Build(in Input, by By) Report {
	if in.Location == nil {
		in.Location = time.UTC
	}
	items := map[string]item.Item{}
	for _, it := range in.Items {
		items[it.ID.String()] = it
	}
	r := Report{From: in.From.In(in.Location), By: by, LooseEnds: in.LooseEnds}
	groups := map[string]*group{}
	get := func(name string, at time.Time) *group {
		g, ok := groups[name]
		if !ok {
			g = &group{row: Row{Name: name}, moved: map[string]bool{}, done: map[string]bool{}, first: at}
			groups[name] = g
		}
		return g
	}
	for _, m := range in.Moves {
		if m.From == "" { // made, not moved
			continue
		}
		it := items[m.Item]
		title := it.Title
		if title == "" {
			title = "a task since deleted"
		}
		switch m.To {
		case "done":
			r.Wins = append(r.Wins, title)
		case "parked", "dropped":
			r.LetGo = append(r.LetGo, title+" ("+m.To+")")
		case "going_cold":
			r.WentCold = append(r.WentCold, title)
		}
		g := get(nameFor(by, m.At, in.Location, it.Links["repo"], toolOf(it.Author)), m.At)
		g.moved[m.Item] = true
		if m.To == "done" {
			g.done[m.Item] = true
		}
	}
	for _, w := range in.Work {
		repo := w.Repo
		if repo == "" {
			repo = items[w.Item].Links["repo"]
		}
		tool := w.Tool
		if tool == "" {
			tool = "you"
		}
		g := get(nameFor(by, w.At, in.Location, repo, tool), w.At)
		g.row.Tokens += w.Tokens
		g.row.Added += w.Added
		g.row.Removed += w.Removed
	}

	r.Total.Name = "Total"
	moved, done := map[string]bool{}, map[string]bool{}
	for _, g := range groups {
		g.row.Moved, g.row.Done = len(g.moved), len(g.done)
		r.Rows = append(r.Rows, g.row)
		for id := range g.moved {
			moved[id] = true
		}
		for id := range g.done {
			done[id] = true
		}
		r.Total.Tokens += g.row.Tokens
		r.Total.Added += g.row.Added
		r.Total.Removed += g.row.Removed
	}
	r.Total.Moved, r.Total.Done = len(moved), len(done)
	sort.Slice(r.Rows, func(i, j int) bool {
		a, b := r.Rows[i], r.Rows[j]
		if by == ByDay {
			return groups[a.Name].first.Before(groups[b.Name].first)
		}
		if (a.Name == noProject) != (b.Name == noProject) {
			return b.Name == noProject
		}
		return a.Name < b.Name
	})
	return r
}

func nameFor(by By, at time.Time, loc *time.Location, repo, tool string) string {
	switch by {
	case ByDay:
		return at.In(loc).Format("Mon 2 Jan")
	case ByTool:
		return tool
	}
	if repo == "" {
		return noProject
	}
	return filepath.Base(repo)
}

// toolOf names the AI tool behind an author such as "tool:claude-code",
// or "you".
func toolOf(author string) string {
	if t, ok := strings.CutPrefix(author, "tool:"); ok && t != "herd" {
		return t
	}
	return "you"
}

// Tokens writes a token count the short way: 950, 95k, 1.2M.
func Tokens(n int64) string {
	switch {
	case n >= 10_000_000:
		return strconv.FormatInt(n/1_000_000, 10) + "M"
	case n >= 1_000_000:
		return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64), ".0") + "M"
	case n >= 1_000:
		return strconv.FormatInt(n/1_000, 10) + "k"
	}
	return strconv.FormatInt(n, 10)
}

// Markdown writes the recap for pasting into a standup or review.
func Markdown(r Report) string {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	p("# Week of %s\n\n## Wins\n\n", r.From.Format("2 Jan 2006"))
	if len(r.Wins)+len(r.LetGo) == 0 {
		p("Nothing finished this week, and that's fine.\n")
	}
	for _, w := range r.Wins {
		p("- %s\n", w)
	}
	for _, l := range r.LetGo {
		p("- Let go on purpose: %s\n", l)
	}
	if len(r.Rows) > 0 {
		head := map[By]string{ByProject: "Project", ByDay: "Day", ByTool: "Tool"}[r.By]
		p("\n## By %s\n\n| %s | Plans moved | Done | Tokens | Lines +/- |\n| --- | --- | --- | --- | --- |\n", r.By, head)
		row := func(name string, x Row) {
			p("| %s | %d | %d | %s | +%d / -%d |\n", name, x.Moved, x.Done, Tokens(x.Tokens), x.Added, x.Removed)
		}
		for _, x := range r.Rows {
			row(x.Name, x)
		}
		row("**Total**", r.Total)
	}
	if len(r.WentCold) > 0 || r.LooseEnds > 0 {
		p("\n")
	}
	if len(r.WentCold) > 0 {
		p("Went cold: %s\n", strings.Join(r.WentCold, ", "))
	}
	if r.LooseEnds > 0 {
		p("Loose ends found: %d\n", r.LooseEnds)
	}
	if len(r.AcrossMachines) > 0 {
		p("\n## Across machines\n\n")
		for _, a := range r.AcrossMachines {
			p("- %s\n", a)
		}
	}
	return b.String()
}
