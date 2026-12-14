package drift_test

import (
	"strings"
	"testing"
	"time"

	"herd/internal/drift"
)

var at = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

func TestKeyMatchesTheSameRemoteWrittenDifferently(t *testing.T) {
	want := "github.com/acme/gantry-ops"
	for _, remote := range []string{
		"git@github.com:acme/gantry-ops.git",
		"https://github.com/acme/gantry-ops",
		"https://user@GitHub.com/acme/gantry-ops.git/",
		"ssh://git@github.com/acme/gantry-ops.git",
		"ssh://git@github.com:22/acme/gantry-ops.git",
	} {
		if got := drift.Key(remote, "/x"); got != want {
			t.Errorf("Key(%q) = %q", remote, got)
		}
	}
	for _, remote := range []string{"/srv/git/herd-core.git", "file:///srv/git/herd-core.git", "/srv/git/herd-core/"} {
		if got := drift.Key(remote, "/x"); got != "file:/srv/git/herd-core" {
			t.Errorf("Key(%q) = %q", remote, got)
		}
	}
	if got := drift.Key("", "/home/me/notes"); got != "path:/home/me/notes" {
		t.Errorf("no remote: %q", got)
	}
}

// commits returns hashes newest first: c(5,1) is c5 c4 c3 c2 c1.
func commits(prefix string, from, to int) []string {
	var out []string
	for i := from; i >= to; i-- {
		out = append(out, prefix+string(rune('0'+i)))
	}
	return out
}

func repo(path string, branches ...drift.Branch) drift.Repo {
	return drift.Repo{Remote: "git@github.com:acme/herd-core.git", Path: path, Branches: branches}
}

func TestOneMachineMeansNoWarning(t *testing.T) {
	got := drift.Find([]drift.Report{{Machine: "laptop", Repos: []drift.Repo{repo("/a")}}}, drift.Options{Duplicates: true, Divergence: true})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestADuplicateInSync(t *testing.T) {
	main := drift.Branch{Name: "main", Head: "c3", Recent: commits("c", 3, 1)}
	reports := []drift.Report{
		{Machine: "laptop", At: at, Repos: []drift.Repo{repo("/code/herd-core", main)}},
		{Machine: "devbox", At: at, Repos: []drift.Repo{repo("/srv/herd-core", main)}},
	}
	got := drift.Find(reports, drift.Options{Duplicates: true})
	if len(got) != 1 || got[0].State != drift.Level || got[0].Name != "herd-core" || len(got[0].Copies) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Summary != "Duplicate, in sync" {
		t.Fatalf("summary %q", got[0].Summary)
	}
	if got := drift.Find(reports, drift.Options{Divergence: true}); len(got) != 0 {
		t.Fatalf("divergence alone warns about copies in sync: %+v", got)
	}
}

func TestOneMachineAhead(t *testing.T) {
	reports := []drift.Report{
		{Machine: "laptop", Repos: []drift.Repo{repo("/a", drift.Branch{Name: "main", Head: "c5", Unpushed: 2, Recent: commits("c", 5, 1)})}},
		{Machine: "devbox", Repos: []drift.Repo{repo("/b", drift.Branch{Name: "main", Head: "c2", Recent: commits("c", 2, 1)})}},
	}
	got := drift.Find(reports, drift.Options{Divergence: true})
	if len(got) != 1 || got[0].State != drift.Ahead || got[0].Leader != "laptop" {
		t.Fatalf("got %+v", got)
	}
	want := "laptop ahead by 3 commits (2 unpushed) on main, devbox behind"
	if got[0].Summary != want {
		t.Fatalf("summary %q, want %q", got[0].Summary, want)
	}
}

func TestDivergedBranches(t *testing.T) {
	reports := []drift.Report{
		{Machine: "laptop", Repos: []drift.Repo{repo("/a", drift.Branch{Name: "main", Head: "l4", Unpushed: 1, Recent: append([]string{"l4"}, commits("c", 3, 1)...)})}},
		{Machine: "devbox", Repos: []drift.Repo{repo("/b", drift.Branch{Name: "main", Head: "d4", Unpushed: 1, Recent: append([]string{"d4"}, commits("c", 3, 1)...)})}},
	}
	got := drift.Find(reports, drift.Options{Divergence: true})
	if len(got) != 1 || got[0].State != drift.Diverged || got[0].Leader != "" {
		t.Fatalf("got %+v", got)
	}
	if !strings.Contains(got[0].Summary, "diverged on main") {
		t.Fatalf("summary %q", got[0].Summary)
	}
}

func TestThreeMachinesAndABranchOnOnlyOne(t *testing.T) {
	reports := []drift.Report{
		{Machine: "laptop", Repos: []drift.Repo{repo("/a",
			drift.Branch{Name: "main", Head: "c4", Recent: commits("c", 4, 1)},
			drift.Branch{Name: "spike", Head: "s1", Unpushed: 1, Recent: []string{"s1"}})}},
		{Machine: "devbox", Repos: []drift.Repo{repo("/b", drift.Branch{Name: "main", Head: "c3", Recent: commits("c", 3, 1)})}},
		{Machine: "homelab", Repos: []drift.Repo{repo("/c", drift.Branch{Name: "main", Head: "c4", Recent: commits("c", 4, 1)})}},
	}
	got := drift.Find(reports, drift.Options{Duplicates: true, Divergence: true})
	if len(got) != 1 || got[0].State != drift.Ahead || len(got[0].Copies) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Summary != "homelab and laptop ahead by 1 commit on main, devbox behind" {
		t.Fatalf("summary %q", got[0].Summary)
	}
}

func TestReposWithoutARemoteMatchByPath(t *testing.T) {
	r := drift.Repo{Path: "/home/me/notes"}
	got := drift.Find([]drift.Report{{Machine: "a", Repos: []drift.Repo{r}}, {Machine: "b", Repos: []drift.Repo{r}}}, drift.Options{Duplicates: true})
	if len(got) != 1 || got[0].Name != "notes" {
		t.Fatalf("got %+v", got)
	}
}

func TestTwoCopiesOnOneMachineAreNotADuplicate(t *testing.T) {
	got := drift.Find([]drift.Report{{Machine: "a", Repos: []drift.Repo{repo("/x"), repo("/y")}}}, drift.Options{Duplicates: true})
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}
