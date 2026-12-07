// Package handoff holds the built-in Send to tool targets: a file in a
// folder you pick, the clipboard, and your editor. Every target gets the
// plan in the shared item format, Markdown with YAML front matter, so any
// other tool needs only one adapter that reads it.
//
// The file target runs in the daemon, which knows the watched repos, and
// never writes into one except under its .herd folder. The clipboard and
// editor run where you are, in the CLI or TUI, since the daemon may have
// neither.
package handoff

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"herd/internal/item"
)

// ErrInsideRepo is returned for a folder inside a watched repo but not in
// its .herd folder.
var ErrInsideRepo = errors.New("herd only writes into a repo's .herd folder")

// File writes plans into a folder.
type File struct {
	// Repos lists the watched repos, which are off limits outside .herd.
	Repos func() []string
}

// Import writes the plan file into dir and returns its path. It never
// replaces a file that is already there.
func (f File) Import(_ context.Context, plan item.Item, file []byte, dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("which folder? give one, or set handoff.dir in config.yaml")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := f.guard(dir); err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", dir)
	}
	path := filepath.Join(dir, plan.FileName())
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a folder the person chose
	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("%s is already there; Herd won't replace it: %w", path, fs.ErrExist)
	}
	if err != nil {
		return "", err
	}
	if _, err := out.Write(file); err != nil {
		_ = out.Close()
		return "", err
	}
	return path, out.Close()
}

// guard refuses a folder inside a watched repo but outside its .herd
// folder, comparing both as written and with symlinks resolved.
func (f File) guard(dir string) error {
	if f.Repos == nil {
		return nil
	}
	dirs := []string{dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dirs = append(dirs, real)
	}
	for _, r := range f.Repos() {
		roots := []string{r}
		if real, err := filepath.EvalSymlinks(r); err == nil {
			roots = append(roots, real)
		}
		for _, d := range dirs {
			for _, root := range roots {
				if within(d, root) && !within(d, filepath.Join(root, ".herd")) {
					return fmt.Errorf("%w: %s is in %s", ErrInsideRepo, dir, r)
				}
			}
		}
	}
	return nil
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ClipboardCommand is the command that puts its standard input on the
// clipboard on goos. have says whether a program is installed.
func ClipboardCommand(goos string, have func(string) bool) ([]string, error) {
	switch goos {
	case "darwin":
		return []string{"pbcopy"}, nil
	case "windows":
		return []string{"clip"}, nil
	}
	for _, c := range [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}} {
		if have(c[0]) {
			return c, nil
		}
	}
	return nil, errors.New("no clipboard tool found; install wl-copy, xclip or xsel")
}

// EditorCommand is $VISUAL, else $EDITOR, else vi, split into words.
func EditorCommand(getenv func(string) string) []string {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(getenv(k)); len(f) > 0 {
			return f
		}
	}
	return []string{"vi"}
}
