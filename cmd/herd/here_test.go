package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRepo makes a folder that looks like a repo on branch, without
// running git, and returns it.
func fakeRepo(t *testing.T, branch string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/"+branch+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "cmd"), 0o700); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestAddInsideARepoLinksItsRepoAndBranch(t *testing.T) {
	home := withDaemon(t)
	repo := fakeRepo(t, "feat/ops")
	out, errOut, code := herdIn(t, home, filepath.Join(repo, "cmd"), "add", "Ops API")
	if code != 0 || !strings.Contains(out, "linked to "+repo+" on feat/ops") {
		t.Fatalf("add: %d %q %q", code, out, errOut)
	}
	shown, _, _ := herd(t, home, "show", strings.Fields(out)[0])
	if !strings.Contains(shown, "repo: "+repo) || !strings.Contains(shown, "branch: feat/ops") {
		t.Fatalf("show: %q", shown)
	}
}

func TestAddOnTheDefaultBranchLinksOnlyTheRepo(t *testing.T) {
	home := withDaemon(t)
	repo := fakeRepo(t, "main")
	out, _, _ := herdIn(t, home, repo, "add", "Tidy up")
	shown, _, _ := herd(t, home, "show", strings.Fields(out)[0])
	if !strings.Contains(shown, "repo: "+repo) || strings.Contains(shown, "branch:") {
		t.Fatalf("show: %q", shown)
	}
	if !strings.Contains(out, "linked to "+repo+"\n") {
		t.Fatalf("add: %q", out)
	}
}

func TestAddHereFalseAndExplicitLinksWin(t *testing.T) {
	home := withDaemon(t)
	repo := fakeRepo(t, "feat/ops")
	out, _, _ := herdIn(t, home, repo, "add", "--here=false", "Unrelated idea")
	if strings.Contains(out, "linked") {
		t.Fatalf("add --here=false: %q", out)
	}
	shown, _, _ := herd(t, home, "show", strings.Fields(out)[0])
	if strings.Contains(shown, "repo:") {
		t.Fatalf("linked anyway: %q", shown)
	}
	out, errOut, code := herdIn(t, home, repo, "add", "--link", "branch=mine", "Mine")
	if code != 0 {
		t.Fatalf("add --link: %d %q", code, errOut)
	}
	shown, _, _ = herd(t, home, "show", strings.Fields(out)[0])
	if !strings.Contains(shown, "repo: "+repo) || !strings.Contains(shown, "branch: mine") {
		t.Fatalf("show: %q", shown)
	}
	if _, _, code := herdIn(t, home, repo, "add", "--link", "nonsense", "x"); code != 2 {
		t.Fatalf("bad --link: code %d", code)
	}
}

func TestANoteIsNotLinkedToTheFolder(t *testing.T) {
	home := withDaemon(t)
	repo := fakeRepo(t, "feat/ops")
	out, _, _ := herdIn(t, home, repo, "add", "--note", "a thought")
	if strings.Contains(out, "linked") {
		t.Fatalf("note linked: %q", out)
	}
}
