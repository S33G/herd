package handoff_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"herd/internal/handoff"
	"herd/internal/item"
)

func plan() item.Item {
	return item.Item{ID: ulid.Make(), Type: item.Task, Title: "Ops API plan"}
}

func TestFileWritesThePlanWhereYouSay(t *testing.T) {
	dir := t.TempDir()
	it := plan()
	got, err := handoff.File{}.Import(t.Context(), it, []byte("plan body"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, it.FileName()) {
		t.Fatalf("wrote %s", got)
	}
	if data, _ := os.ReadFile(got); string(data) != "plan body" {
		t.Fatalf("file holds %q", data)
	}
}

func TestFileNeverWritesIntoAWatchedRepo(t *testing.T) {
	repo := t.TempDir()
	f := handoff.File{Repos: func() []string { return []string{repo} }}
	if _, err := f.Import(t.Context(), plan(), []byte("x"), filepath.Join(repo, "docs")); !errors.Is(err, handoff.ErrInsideRepo) {
		t.Fatalf("into the repo: %v", err)
	}
	if _, err := f.Import(t.Context(), plan(), []byte("x"), repo); !errors.Is(err, handoff.ErrInsideRepo) {
		t.Fatalf("into the repo root: %v", err)
	}
	// Its .herd folder is Herd's own, so a plan may go there.
	plans := filepath.Join(repo, ".herd", "plans")
	if err := os.MkdirAll(plans, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Import(t.Context(), plan(), []byte("x"), plans); err != nil {
		t.Fatalf("into .herd/plans: %v", err)
	}
	// Even through a ".." that leads back in.
	sneaky := filepath.Join(repo, ".herd", "..", "src")
	if _, err := f.Import(t.Context(), plan(), []byte("x"), sneaky); !errors.Is(err, handoff.ErrInsideRepo) {
		t.Fatalf("through ..: %v", err)
	}
}

func TestFileNeedsAFolderThatExists(t *testing.T) {
	if _, err := (handoff.File{}).Import(t.Context(), plan(), []byte("x"), filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("wrote into a missing folder")
	}
	if _, err := (handoff.File{}).Import(t.Context(), plan(), []byte("x"), ""); err == nil {
		t.Fatal("wrote with no folder")
	}
}

func TestFileDoesntOverwriteAnotherPlan(t *testing.T) {
	dir := t.TempDir()
	it := plan()
	if err := os.WriteFile(filepath.Join(dir, it.FileName()), []byte("someone's edits"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := (handoff.File{}).Import(t.Context(), it, []byte("new"), dir)
	if !errors.Is(err, fs.ErrExist) || !strings.Contains(err.Error(), "is already there; Herd won't replace it") {
		t.Fatalf("got %v", err)
	}
}

func TestClipboardCommand(t *testing.T) {
	cases := map[string]string{"darwin": "pbcopy", "windows": "clip"}
	for goos, want := range cases {
		cmd, err := handoff.ClipboardCommand(goos, func(string) bool { return true })
		if err != nil || cmd[0] != want {
			t.Errorf("%s: %v %v", goos, cmd, err)
		}
	}
	have := map[string]bool{"xclip": true}
	cmd, err := handoff.ClipboardCommand("linux", func(name string) bool { return have[name] })
	if err != nil || strings.Join(cmd, " ") != "xclip -selection clipboard" {
		t.Fatalf("linux with xclip: %v %v", cmd, err)
	}
	if _, err := handoff.ClipboardCommand("linux", func(string) bool { return false }); err == nil {
		t.Fatal("no clipboard tool should be an error")
	}
}

func TestEditorCommand(t *testing.T) {
	env := map[string]string{"VISUAL": "code --wait", "EDITOR": "vi"}
	if got := handoff.EditorCommand(func(k string) string { return env[k] }); strings.Join(got, " ") != "code --wait" {
		t.Fatalf("VISUAL first: %v", got)
	}
	delete(env, "VISUAL")
	if got := handoff.EditorCommand(func(k string) string { return env[k] }); strings.Join(got, " ") != "vi" {
		t.Fatalf("then EDITOR: %v", got)
	}
	if got := handoff.EditorCommand(func(string) string { return "" }); got[0] != "vi" {
		t.Fatalf("default: %v", got)
	}
}
