package git

import (
	"os"
	"path/filepath"
	"strings"
)

// Root returns the nearest folder at or above dir that holds a .git
// folder or file, or "" if there is none. It only looks; it runs no git
// command.
func Root(dir string) string {
	for dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
	return ""
}

// HeadBranch returns the branch checked out in the repo or worktree at
// root, read from its HEAD file, or "" when HEAD is detached or can't be
// read. A worktree's .git file is followed to its own HEAD. It runs no
// git command and writes nothing.
func HeadBranch(root string) string {
	if root == "" {
		return ""
	}
	gitDir := filepath.Join(root, ".git")
	if fi, err := os.Stat(gitDir); err != nil {
		return ""
	} else if !fi.IsDir() {
		data, err := os.ReadFile(gitDir) //nolint:gosec // the repo's own .git file, read only
		if err != nil {
			return ""
		}
		dir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
		if !ok {
			return ""
		}
		if gitDir = strings.TrimSpace(dir); !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(root, gitDir)
		}
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD")) //nolint:gosec // the repo's HEAD, read only
	if err != nil {
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref:")
	if !ok {
		return ""
	}
	branch, _ := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/")
	return branch
}
