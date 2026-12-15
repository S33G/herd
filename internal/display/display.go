// Package display holds shared project-path formatting and grouping helpers
// used by the CLI and TUI so every front end labels projects the same way.
package display

import (
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// GeneralGroup names the fallback group for items not linked to any project.
const GeneralGroup = "General"

// ShortPath trims raw and replaces a leading home folder with "~".
func ShortPath(raw, home string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	h := strings.TrimRight(strings.TrimSpace(home), "/\\")
	if h == "" {
		return s
	}
	trimmed := strings.TrimRight(s, "/\\")
	if trimmed == h {
		return "~"
	}
	for _, sep := range []string{"/", "\\"} {
		if strings.HasPrefix(s, h+sep) {
			return "~" + s[len(h):]
		}
	}
	return s
}

// ProjectName returns the short project name from a path, git URL or bare
// repo name, or "" when raw is empty.
func ProjectName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, "/\\")
	if s == "" {
		return ""
	}
	s = strings.TrimSuffix(s, ".git")
	if i := strings.LastIndexAny(s, "/\\:"); i >= 0 && i+1 < len(s) {
		return s[i+1:]
	}
	return filepath.Base(s)
}

// FitPath fits path into maxW terminal cells by left-truncating, so the
// trailing project name stays visible. When possible it breaks on a "/"
// boundary (e.g. "…/team/gantry").
func FitPath(path string, maxW int) string {
	if maxW <= 0 || path == "" {
		return ""
	}
	if ansi.StringWidth(path) <= maxW {
		return path
	}
	if maxW == 1 {
		return "…"
	}
	// Try keeping as many trailing "/segment" parts as fit after "…".
	parts := strings.Split(path, "/")
	if len(parts) > 1 {
		best := ""
		for i := len(parts) - 1; i >= 1; i-- {
			cand := "…/" + strings.Join(parts[i:], "/")
			if ansi.StringWidth(cand) <= maxW {
				best = cand
			} else {
				break
			}
		}
		if best != "" {
			return best
		}
	}
	// Fall back to keeping the rightmost runes that fit after "…".
	rs := []rune(path)
	w := 1 // width of "…"
	start := len(rs)
	for start > 0 {
		rw := ansi.StringWidth(string(rs[start-1]))
		if w+rw > maxW {
			break
		}
		w += rw
		start--
	}
	return "…" + string(rs[start:])
}

// Group holds items that belong to the same project (or to General when Path
// is empty).
type Group[T any] struct {
	Name  string
	Path  string
	Items []T
}

// GroupByProject groups items by their canonical repo path. Linked projects
// keep their first-seen order (preserving recency-sorted input); unlinked
// items are placed last in a single General group.
func GroupByProject[T any](items []T, repoOf func(T) string) []Group[T] {
	if len(items) == 0 {
		return nil
	}
	var out []Group[T]
	byPath := map[string]int{}
	var general []T
	for _, it := range items {
		p := strings.TrimRight(strings.TrimSpace(repoOf(it)), "/\\")
		if p == "" {
			general = append(general, it)
			continue
		}
		idx, ok := byPath[p]
		if !ok {
			idx = len(out)
			byPath[p] = idx
			out = append(out, Group[T]{Name: ProjectName(p), Path: p})
		}
		out[idx].Items = append(out[idx].Items, it)
	}
	if len(general) > 0 {
		out = append(out, Group[T]{Name: GeneralGroup, Items: general})
	}
	return out
}

// HasLinked reports whether any group in gs is linked to a project path.
func HasLinked[T any](gs []Group[T]) bool {
	for _, g := range gs {
		if g.Path != "" {
			return true
		}
	}
	return false
}

// ItemRepo returns repo when non-empty, or inherits the parent's repo via
// parentRepo when parent is set.
func ItemRepo(repo, parent string, parentRepo func(string) string) string {
	if s := strings.TrimSpace(repo); s != "" {
		return s
	}
	if parent == "" || parentRepo == nil {
		return ""
	}
	return strings.TrimSpace(parentRepo(parent))
}
