package board

import (
	"strings"

	"herd/internal/config"
	"herd/internal/item"
)

// Notes picks the notes to show under the display toggles: free-floating
// ones, and the rest grouped by their parent.
func Notes(items []item.Item, t config.Notes, space string) (free []item.Item, byParent map[string][]item.Item) {
	byParent = map[string][]item.Item{}
	if !t.Show {
		return nil, byParent
	}
	for _, it := range items {
		if it.Type != item.Note || !inSpace(it, space) {
			continue
		}
		if !t.FromTools && strings.HasPrefix(it.Author, "tool:") {
			continue
		}
		switch {
		case it.Parent == "":
			if t.FreeFloating {
				free = append(free, it)
			}
		case t.Nest:
			byParent[it.Parent] = append(byParent[it.Parent], it)
		}
	}
	return free, byParent
}
