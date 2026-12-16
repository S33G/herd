package main

import (
	"herd/internal/git"
)

// defaultBranches are branches too broad to link a task to.
var defaultBranches = map[string]bool{"main": true, "master": true, "trunk": true}

// whereAmI returns the repo holding dir and its checked-out branch, read
// from the repo's files without running git. The branch is left out when
// it's a default branch, which every task in the repo shares, or HEAD is
// detached.
func whereAmI(dir string) (repo, branch string) {
	repo = git.Root(dir)
	if repo == "" {
		return "", ""
	}
	branch = git.HeadBranch(repo)
	if defaultBranches[branch] {
		branch = ""
	}
	return repo, branch
}
