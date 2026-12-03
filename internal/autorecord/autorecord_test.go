package autorecord_test

import (
	"crypto/rand"
	"testing"
	"time"

	"herd/internal/autorecord"
	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

func TestDetect(t *testing.T) {
	cases := []struct {
		name  string
		ev    contract.Event
		want  autorecord.Draft
		found bool
	}{
		{
			"new repo",
			contract.Event{Kind: contract.EventRepoCreated, Repo: "/code/gantry-ops"},
			autorecord.Draft{Trigger: contract.EventRepoCreated, Key: "repo_created|/code/gantry-ops", Title: "Set up gantry-ops", State: lifecycle.Captured, Repo: "/code/gantry-ops"},
			true,
		},
		{
			"new branch",
			contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feature/ops-api_v2"},
			autorecord.Draft{Trigger: contract.EventBranchCreated, Key: "branch_created|/code/r|feature/ops-api_v2", Title: "Ops api v2", State: lifecycle.Moving, Repo: "/code/r", Branch: "feature/ops-api_v2"},
			true,
		},
		{
			"push with a subject",
			contract.Event{Kind: contract.EventPush, Repo: "/code/r", Branch: "main", Commit: "abc", Subject: "Fix the login loop"},
			autorecord.Draft{Trigger: contract.EventPush, Key: "push|/code/r|main|abc", Title: "Fix the login loop", State: lifecycle.Done, Repo: "/code/r", Branch: "main"},
			true,
		},
		{
			"push without one",
			contract.Event{Kind: contract.EventPush, Repo: "/code/r", Branch: "hotfix", Commit: "abc"},
			autorecord.Draft{Trigger: contract.EventPush, Key: "push|/code/r|hotfix|abc", Title: "Pushed hotfix", State: lifecycle.Done, Repo: "/code/r", Branch: "hotfix"},
			true,
		},
		{"main is not a task", contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "main"}, autorecord.Draft{}, false},
		{"commits aren't triggers", contract.Event{Kind: contract.EventCommit, Repo: "/code/r", Branch: "x"}, autorecord.Draft{}, false},
		{"no repo", contract.Event{Kind: contract.EventPush, Branch: "x"}, autorecord.Draft{}, false},
	}
	for _, c := range cases {
		got, ok := autorecord.Detect(c.ev)
		if ok != c.found || got != c.want {
			t.Errorf("%s: Detect = %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.found)
		}
	}
}

func TestBranchTitle(t *testing.T) {
	for in, want := range map[string]string{
		"feat/ops-api":           "Ops api",
		"fix/JIRA-12-login-loop": "JIRA 12 login loop",
		"cj/try_things":          "Try things",
		"spike":                  "Spike",
		"feature/":               "feature/",
	} {
		if got := autorecord.BranchTitle(in); got != want {
			t.Errorf("BranchTitle(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestMatchFindsASimilarTaskInTheSameProject(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))
	mk := func(title, repo string, s lifecycle.State) item.Item {
		it, err := item.New(clk, rand.Reader, item.Task, title)
		if err != nil {
			t.Fatal(err)
		}
		it.State = s
		if repo != "" {
			it.Links = map[string]string{"repo": repo}
		}
		return it
	}
	ops := mk("Ops API", "", lifecycle.Planned)
	other := mk("Ops api", "/code/elsewhere", lifecycle.Planned)
	done := mk("Login loop", "/code/r", lifecycle.Done)
	note := mk("Ops api notes", "", lifecycle.Captured)
	note.Type, note.State = item.Note, ""
	tasks := []item.Item{other, done, note, ops}

	d, _ := autorecord.Detect(contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/ops-api"})
	if got, ok := autorecord.Match(d, tasks); !ok || got.ID != ops.ID {
		t.Fatalf("match = %v, %v; want the Ops API task", got.Title, ok)
	}
	d, _ = autorecord.Detect(contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/login-loop"})
	if got, ok := autorecord.Match(d, tasks); ok {
		t.Fatalf("matched a done task %q", got.Title)
	}
	d, _ = autorecord.Detect(contract.Event{Kind: contract.EventBranchCreated, Repo: "/code/r", Branch: "feat/ops"})
	if got, ok := autorecord.Match(d, tasks); ok {
		t.Fatalf("one shared word matched %q", got.Title)
	}
}
