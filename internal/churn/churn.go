// Package churn builds the week's tracking strip: lines added and removed
// from commits, and AI token spend per tool rolled into one total. It
// credits a commit to a tool only by that tool's co-author trailer or by
// a session of that tool on the same work close by in time, so lines per
// tool are approximate. It is pure. See TS-1 in HERD-PLAN.md.
package churn

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"herd/internal/state"
)

// Window is how close in time a session must be to a commit for the
// commit to be credited to the session's tool.
const Window = 30 * time.Minute

// You names the row for lines no tool is credited with.
const You = "you"

// trailerTools maps text in a co-author trailer to the tool that adds it.
// The first match wins.
var trailerTools = []struct{ match, tool string }{
	{"anthropic.com", "claude-code"},
	{"claude", "claude-code"},
	{"openai.com", "codex"},
	{"codex", "codex"},
	{"cursor", "cursor"},
	{"copilot", "copilot"},
	{"aider", "aider"},
	{"gemini", "gemini"},
}

// ToolFromTrailers names the AI tool in a commit's co-author trailer, or
// returns "" when a person (or nobody) is named.
func ToolFromTrailers(trailers map[string]string) string {
	for k, v := range trailers {
		if !strings.EqualFold(k, "Co-Authored-By") {
			continue
		}
		v = strings.ToLower(v)
		for _, t := range trailerTools {
			if strings.Contains(v, t.match) {
				return t.tool
			}
		}
	}
	return ""
}

// Attribute returns a copy of work in which each commit no tool is
// credited with yet goes to the nearest session within Window on the same
// task, or in the same repo when the commit has no task.
func Attribute(work []state.Work) []state.Work {
	out := slices.Clone(work)
	for i, c := range out {
		if c.Kind != "commit" || c.Tool != "" {
			continue
		}
		best, gap := "", Window+1
		for _, s := range work {
			if s.Kind != "session" || s.Tool == "" || !sameWork(c, s) {
				continue
			}
			if d := s.At.Sub(c.At).Abs(); d <= Window && d < gap {
				best, gap = s.Tool, d
			}
		}
		out[i].Tool = best
	}
	return out
}

func sameWork(commit, session state.Work) bool {
	if commit.Item != "" && session.Item == commit.Item {
		return true
	}
	return commit.Item == "" && commit.Repo != "" && session.Repo == commit.Repo
}

// Day is one day's lines.
type Day struct {
	Day     time.Time `json:"day"`
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
}

// Tool is one tool's share. Name is You for lines no tool is credited with.
type Tool struct {
	Name    string `json:"name"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Tokens  int64  `json:"tokens,omitempty"`
}

// Week is the tracking strip for one week.
type Week struct {
	From    time.Time `json:"from"`
	Days    []Day     `json:"days"` // seven, from From
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
	Tokens  int64     `json:"tokens,omitempty"` // zero unless token spend is on
	Tools   []Tool    `json:"tools"`
	// Approximate is always true: Git doesn't record who typed a line.
	Approximate bool `json:"approximate"`
}

// Build totals the week starting at from (midnight in loc), crediting
// commits with Attribute. Lines come from commits only. Token spend is
// left out unless tokens is true.
func Build(from time.Time, loc *time.Location, work []state.Work, tokens bool) Week {
	to := from.AddDate(0, 0, 7)
	w := Week{From: from, Approximate: true}
	for d := range 7 {
		w.Days = append(w.Days, Day{Day: from.AddDate(0, 0, d)})
	}
	tools := map[string]*Tool{}
	tool := func(name string) *Tool {
		if tools[name] == nil {
			tools[name] = &Tool{Name: name}
		}
		return tools[name]
	}
	for _, x := range Attribute(work) {
		if x.At.Before(from) || !x.At.Before(to) {
			continue
		}
		switch x.Kind {
		case "commit":
			local := x.At.In(loc)
			day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
			if i := int(day.Sub(from).Hours()+12) / 24; i >= 0 && i < 7 {
				w.Days[i].Added += x.Added
				w.Days[i].Removed += x.Removed
			}
			w.Added += x.Added
			w.Removed += x.Removed
			name := cmp.Or(x.Tool, You)
			tool(name).Added += x.Added
			tool(name).Removed += x.Removed
		case "session":
			if tokens && x.Tool != "" && x.Tokens > 0 {
				tool(x.Tool).Tokens += x.Tokens
				w.Tokens += x.Tokens
			}
		}
	}
	for _, t := range tools {
		w.Tools = append(w.Tools, *t)
	}
	slices.SortFunc(w.Tools, func(a, b Tool) int {
		if (a.Name == You) != (b.Name == You) {
			if a.Name == You {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(b.Added+b.Removed, a.Added+a.Removed), cmp.Compare(a.Name, b.Name))
	})
	return w
}
