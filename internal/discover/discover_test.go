package discover_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"herd/internal/discover"
)

// mk makes folders, and a .git folder (or file, for a worktree) for repos.
func mk(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		p := filepath.Join(root, filepath.FromSlash(d))
		switch filepath.Base(p) {
		case ".git":
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
		case ".gitfile":
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(p), ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.MkdirAll(p, 0o750); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func rel(t *testing.T, root string, paths []string) []string {
	t.Helper()
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		r, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(r))
	}
	return out
}

func TestFindsReposUnderEachRoot(t *testing.T) {
	root := t.TempDir()
	mk(t, root,
		"code/herd/.git",
		"code/herd/sub/inner/.git", // inside a repo: not searched
		"code/personal/price-tracker/.git",
		"code/personal/notes", // not a repo
		"code/wt/.gitfile",    // a linked worktree has a .git file
		"code/node_modules/dep/.git",
		"work/gantry-ops/.git",
	)
	got, err := discover.Find(discover.Options{
		Roots:  []string{filepath.Join(root, "code"), filepath.Join(root, "work")},
		Ignore: []string{"node_modules"},
		Depth:  3,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"code/herd", "code/personal/price-tracker", "code/wt", "work/gantry-ops"}
	if g := rel(t, root, got); !slices.Equal(g, want) {
		t.Fatalf("got %v, want %v", g, want)
	}
}

func TestDepthLimitsHowFarItLooks(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "a/.git", "x/y/b/.git", "x/y/z/c/.git")
	got, _ := discover.Find(discover.Options{Roots: []string{root}, Depth: 3})
	if g := rel(t, root, got); !slices.Equal(g, []string{"a", "x/y/b"}) {
		t.Fatalf("got %v", g)
	}
}

func TestARootThatIsARepoIsFound(t *testing.T) {
	root := t.TempDir()
	mk(t, root, ".git")
	got, _ := discover.Find(discover.Options{Roots: []string{root}})
	if len(got) != 1 || got[0] != root {
		t.Fatalf("got %v", got)
	}
}

func TestMissingRootsAreSkipped(t *testing.T) {
	got, err := discover.Find(discover.Options{Roots: []string{filepath.Join(t.TempDir(), "nope")}})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestIgnorePatternsMatchNamesAndGlobs(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "keep/.git", "tmp-1/.git", "archive/old/.git")
	got, _ := discover.Find(discover.Options{Roots: []string{root}, Ignore: []string{"tmp-*", "archive"}, Depth: 3})
	if g := rel(t, root, got); !slices.Equal(g, []string{"keep"}) {
		t.Fatalf("got %v", g)
	}
}

func TestSymlinksAreNotFollowed(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	mk(t, other, "loop/.git")
	if err := os.Symlink(other, filepath.Join(root, "link")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	got, _ := discover.Find(discover.Options{Roots: []string{root}, Depth: 3})
	if len(got) != 0 {
		t.Fatalf("followed a symlink: %v", got)
	}
}

func TestHiddenFoldersAreSkipped(t *testing.T) {
	root := t.TempDir()
	mk(t, root, ".cache/thing/.git", "seen/.git")
	got, _ := discover.Find(discover.Options{Roots: []string{root}, Depth: 3})
	if g := rel(t, root, got); !slices.Equal(g, []string{"seen"}) {
		t.Fatalf("got %v", g)
	}
}
