package git

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseRefs(t *testing.T) {
	out := "refs/heads/main\x00aaa\x00refs/remotes/origin/main\x00ahead 2, behind 1\n" +
		"refs/heads/feat\x00bbb\x00\x00\n" +
		"refs/heads/old\x00ccc\x00refs/remotes/origin/old\x00gone\n" +
		"refs/remotes/origin/main\x00ddd\x00\x00\n" +
		"refs/remotes/origin/HEAD\x00ddd\x00\x00\n"
	got := parseRefs(out)
	if len(got) != 3 {
		t.Fatalf("got %d branches: %+v", len(got), got)
	}
	main := got[0]
	if main.Name != "main" || main.Head != "aaa" || main.Upstream != "origin/main" || main.UpstreamHead != "ddd" || main.Ahead != 2 || main.Behind != 1 {
		t.Fatalf("main = %+v", main)
	}
	if f := got[1]; f.Name != "feat" || f.Upstream != "" || f.Ahead != 0 {
		t.Fatalf("feat = %+v", f)
	}
	if o := got[2]; !o.UpstreamGone || o.UpstreamHead != "" {
		t.Fatalf("old = %+v", o)
	}
}

func TestParseWorktrees(t *testing.T) {
	out := "worktree /code/a\nHEAD 111\nbranch refs/heads/main\n\n" +
		"worktree /code/a-wt\nHEAD 222\nbranch refs/heads/feat/x\nlocked on a usb disk\n\n" +
		"worktree /tmp/gone\nHEAD 333\ndetached\nprunable gitdir file points to non-existent location\n\n"
	got := parseWorktrees(out)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Path != filepath.FromSlash("/code/a") || got[0].Branch != "main" || got[0].Head != "111" || got[0].Locked {
		t.Fatalf("main worktree = %+v", got[0])
	}
	if got[1].Branch != "feat/x" || !got[1].Locked {
		t.Fatalf("second = %+v", got[1])
	}
	if got[2].Branch != "" || !got[2].Detached || !got[2].Prunable {
		t.Fatalf("third = %+v", got[2])
	}
}

func TestParseStashes(t *testing.T) {
	out := "stash@{0}\x001765000000\x00WIP on main: abc tidy\nstash@{1}\x001764000000\x00On feat: try\n"
	got := parseStashes(out)
	if len(got) != 2 || got[0].Ref != "stash@{0}" || got[0].Message != "WIP on main: abc tidy" || !got[0].Time.Equal(time.Unix(1765000000, 0)) {
		t.Fatalf("got %+v", got)
	}
}

func TestParseLog(t *testing.T) {
	out := "\x1eaaa\x001765000000\x00Sam\x00Add the API\x00Herd: 01ABCD\nCo-authored-by: Bot <b@x>\n\x00\n\n3\t1\tmain.go\n-\t-\tlogo.png\n10\t0\tapi.go\n" +
		"\x1ebbb\x001764990000\x00Sam\x00First\x00\x00\n"
	got := parseLog(out)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	c := got[0]
	if c.Hash != "aaa" || c.Subject != "Add the API" || c.Author != "Sam" || c.Added != 13 || c.Removed != 1 {
		t.Fatalf("commit = %+v", c)
	}
	if c.Trailers["Herd"] != "01ABCD" || c.Trailers["Co-authored-by"] != "Bot <b@x>" {
		t.Fatalf("trailers = %v", c.Trailers)
	}
	if got[1].Hash != "bbb" || got[1].Added != 0 || len(got[1].Trailers) != 0 {
		t.Fatalf("second = %+v", got[1])
	}
}

func TestOnlyReadOnlyCommandsRun(t *testing.T) {
	for _, args := range [][]string{{"fetch"}, {"commit", "-m", "x"}, {"worktree", "prune"}, {"stash", "drop"}, {"gc"}, {"push"}, {"config", "user.name", "x"}, {"remote", "update"}} {
		if err := readOnly(args); err == nil {
			t.Errorf("%v allowed", args)
		}
	}
	for _, args := range [][]string{{"log", "-1"}, {"worktree", "list", "--porcelain"}, {"stash", "list"}, {"config", "--get", "remote.origin.url"}, {"status", "--porcelain"}} {
		if err := readOnly(args); err != nil {
			t.Errorf("%v refused: %v", args, err)
		}
	}
}

func TestParseStatus(t *testing.T) {
	out := " M a.go\x00D  b.go\x00R  new.go\x00old.go\x00?? dir/c.go\x00"
	got := parseStatus(out)
	want := []Change{{"M", "a.go"}, {"D", "b.go"}, {"R", "new.go"}, {"?", "dir/c.go"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
