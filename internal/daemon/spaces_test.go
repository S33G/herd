package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"herd/internal/config"
)

func writeRepoConfig(t *testing.T, repo, body string) {
	t.Helper()
	dir := filepath.Join(repo, ".herd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSpacesForPrefersPinnedProjectSpace(t *testing.T) {
	repo := t.TempDir()
	writeRepoConfig(t, repo, "spaces: [repo_default]\n")
	cfg := config.Config{
		Spaces:        map[string][]string{"work": {filepath.Dir(repo)}},
		ProjectSpaces: map[string]string{repo: "personal"},
	}
	got := spacesFor(cfg, repo)
	if len(got) != 1 || got[0] != "personal" {
		t.Errorf("spacesFor = %v, want [personal]", got)
	}
}

func TestSpacesForFallsBackToFolderMapping(t *testing.T) {
	repo := t.TempDir()
	writeRepoConfig(t, repo, "spaces: [repo_default]\n")
	cfg := config.Config{
		Spaces: map[string][]string{"work": {repo}},
	}
	got := spacesFor(cfg, repo)
	if len(got) != 1 || got[0] != "work" {
		t.Errorf("spacesFor = %v, want [work]", got)
	}
}

func TestSpacesForFallsBackToRepoConfig(t *testing.T) {
	repo := t.TempDir()
	writeRepoConfig(t, repo, "spaces: [repo_default]\n")
	got := spacesFor(config.Config{}, repo)
	if len(got) != 1 || got[0] != "repo_default" {
		t.Errorf("spacesFor = %v, want [repo_default]", got)
	}
}
