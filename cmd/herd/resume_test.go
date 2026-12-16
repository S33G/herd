package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeCommand(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  session_resume: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home = withDaemonAt(t, home)
	out, _, _ := herd(t, home, "add", "Ops API")
	ref := strings.Fields(out)[0]
	herd(t, home, "add", "--note", "--parent", ref, "use chi, not gin")
	out, errOut, code := herd(t, home, "resume", ref)
	if code != 0 || !strings.Contains(out, "Ops API") || !strings.Contains(out, "use chi, not gin") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
	if _, _, code := herd(t, home, "resume"); code != 2 {
		t.Fatalf("no ref: code %d", code)
	}
}

func resumeHome(t *testing.T) string {
	t.Helper()
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  session_resume: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return withDaemonAt(t, home)
}

func TestResumeWithNoRefPicksTheTaskOnThisBranch(t *testing.T) {
	home := resumeHome(t)
	repo := fakeRepo(t, "feat/ops")
	herdIn(t, home, repo, "add", "Ops API")
	herdIn(t, home, repo, "add", "--link", "branch=other", "Something else")
	out, errOut, code := herdIn(t, home, filepath.Join(repo, "cmd"), "resume")
	if code != 0 || !strings.Contains(out, "Ops API") || strings.Contains(out, "Something else") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
}

func TestResumeWithNoRefFallsBackToTheRepositorysOneDoingTask(t *testing.T) {
	home := resumeHome(t)
	repo := fakeRepo(t, "main")
	out, _, _ := herdIn(t, home, repo, "add", "Tidy up")
	herd(t, home, "move", strings.Fields(out)[0], "moving")
	herdIn(t, home, repo, "add", "Later")
	out, errOut, code := herdIn(t, home, repo, "resume")
	if code != 0 || !strings.Contains(out, "Tidy up") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
}

func TestResumeWithNoRefListsCandidatesWhenUnsure(t *testing.T) {
	home := resumeHome(t)
	repo := fakeRepo(t, "feat/ops")
	a, _, _ := herdIn(t, home, repo, "add", "Ops API")
	b, _, _ := herdIn(t, home, repo, "add", "Ops docs")
	out, errOut, code := herdIn(t, home, repo, "resume")
	if code != 0 || !strings.Contains(out, strings.Fields(a)[0]) || !strings.Contains(out, strings.Fields(b)[0]) ||
		!strings.Contains(out, "herd resume <ref>") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
}

func TestResumeWithNoRefSaysCalmlyWhenNothingMatches(t *testing.T) {
	home := resumeHome(t)
	repo := fakeRepo(t, "feat/new")
	herdIn(t, home, repo, "add", "--link", "branch=other", "Something else")
	out, errOut, code := herdIn(t, home, repo, "resume")
	if code != 0 || !strings.Contains(out, "Nothing open is linked to") || !strings.Contains(out, "Something else") ||
		!strings.Contains(out, "No loose ends here") {
		t.Fatalf("resume: %d %q %q", code, out, errOut)
	}
}
