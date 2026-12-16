// Package autorecord decides when work nobody wrote down becomes a task,
// and what that task is called. It follows "Auto-recorded tasks: the
// rules" in the plan: rule-based titles from repo names, branch names and
// commit subjects, and a match against existing tasks before anything new
// is made. It is pure; storing, batching and dismissal memory live in core.
package autorecord

import (
	"path/filepath"
	"strings"
	"unicode"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// Draft is a task Herd would record for an event.
type Draft struct {
	Trigger contract.EventKind
	Key     string // names the detection, so it is recorded or dismissed once
	Title   string
	State   lifecycle.State
	Repo    string
	Branch  string
}

// mainBranches never get a task of their own: work there is everyone's.
var mainBranches = map[string]bool{"main": true, "master": true, "trunk": true, "develop": true, "HEAD": true}

// MainBranch says whether a branch is one everyone shares, such as main,
// so work there belongs to no one task.
func MainBranch(b string) bool { return mainBranches[b] }

// Detect says whether an event with no task behind it should become one:
// a new repo, a new branch, or a push.
func Detect(ev contract.Event) (Draft, bool) {
	if ev.Repo == "" {
		return Draft{}, false
	}
	d := Draft{Trigger: ev.Kind, Repo: ev.Repo, Branch: ev.Branch}
	switch ev.Kind {
	case contract.EventRepoCreated:
		d.Key = key(ev.Kind, ev.Repo)
		d.Title = "Set up " + filepath.Base(ev.Repo)
		d.State = lifecycle.Captured
	case contract.EventBranchCreated:
		if ev.Branch == "" || mainBranches[ev.Branch] {
			return Draft{}, false
		}
		d.Key = key(ev.Kind, ev.Repo, ev.Branch)
		d.Title = BranchTitle(ev.Branch)
		d.State = lifecycle.Moving
	case contract.EventPush:
		if ev.Branch == "" {
			return Draft{}, false
		}
		d.Key = key(ev.Kind, ev.Repo, ev.Branch, ev.Commit)
		d.Title = strings.TrimSpace(ev.Subject)
		if d.Title == "" {
			d.Title = "Pushed " + ev.Branch
		}
		d.State = lifecycle.Done
	default:
		return Draft{}, false
	}
	return d, true
}

func key(kind contract.EventKind, parts ...string) string {
	return string(kind) + "|" + strings.Join(parts, "|")
}

// BranchTitle turns a branch name into a title: the last part of the
// name, with dashes and underscores as spaces and a capital first letter.
func BranchTitle(branch string) string {
	name := branch[strings.LastIndex(branch, "/")+1:]
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }), " ")
	if name == "" {
		return branch
	}
	r := []rune(name)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// Match finds an open task in the same project with a similar title: the
// same words, or every word of the shorter title (at least two) found in
// the other. A task in the same project has the draft's repo link or none.
func Match(d Draft, tasks []item.Item) (item.Item, bool) {
	want := words(d.Title)
	for _, t := range tasks {
		if t.Type != item.Task || t.State.Column() == lifecycle.DoneColumn {
			continue
		}
		if r := t.Links["repo"]; r != "" && filepath.Clean(r) != filepath.Clean(d.Repo) {
			continue
		}
		if similar(want, words(t.Title)) {
			return t, true
		}
	}
	return item.Item{}, false
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func similar(a, b []string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 2 && len(a) != len(b) || len(a) == 0 {
		return false
	}
	have := map[string]bool{}
	for _, w := range b {
		have[w] = true
	}
	for _, w := range a {
		if !have[w] {
			return false
		}
	}
	return true
}
