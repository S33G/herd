// Package discover finds git repos under the folders a person names, for
// the optional discovery module. It only lists folders: it never runs git,
// reads files or follows symlinks.
package discover

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DefaultDepth is how many folders deep Find looks when no depth is set.
const DefaultDepth = 3

// Options say where to look.
type Options struct {
	Roots  []string // parent folders to search
	Ignore []string // folder names or globs (filepath.Match) to skip
	Depth  int      // folders below each root to look in; 0 means DefaultDepth
}

// Find returns every repo under the roots, sorted. A repo is a folder with
// a .git folder or file. Hidden folders are skipped. Find doesn't look inside repos, so submodules and
// nested checkouts belong to the repo around them.
func Find(o Options) ([]string, error) {
	depth := o.Depth
	if depth <= 0 {
		depth = DefaultDepth
	}
	seen := map[string]bool{}
	var found []string
	for _, root := range o.Roots {
		root = filepath.Clean(root)
		err := walk(root, 0, depth, o.Ignore, func(repo string) {
			if !seen[repo] {
				seen[repo] = true
				found = append(found, repo)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(found)
	return found, nil
}

func walk(dir string, level, depth int, ignore []string, found func(string)) error {
	if isRepo(dir) {
		found(dir)
		return nil
	}
	if level >= depth {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		// DirEntry reports a symlink as a symlink, not a folder, so links
		// are never followed.
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || ignored(e.Name(), ignore) {
			continue
		}
		if err := walk(filepath.Join(dir, e.Name()), level+1, depth, ignore, found); err != nil {
			return err
		}
	}
	return nil
}

func isRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func ignored(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := filepath.Match(p, name); ok || p == name {
			return true
		}
	}
	return false
}
