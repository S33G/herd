package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"herd/internal/item"
)

// crumbSep separates the parts of a breadcrumb.
const crumbSep = " · "

// breadcrumb says where a task got to, from what Herd can read: its
// branch, the last commit there, files left uncommitted and its latest
// note, such as `on feat/ops · last commit "add routes" · 3 files
// uncommitted · note: use chi`. With nothing to go on it says when the
// task went quiet. Reading the repo is best effort; a repo that can't be
// read just leaves its parts out.
func (c *Core) breadcrumb(ctx context.Context, it item.Item, quietSince time.Time) string {
	res, _ := c.gather(ctx, it)
	var parts []string
	if res.Branch != "" {
		parts = append(parts, "on "+res.Branch)
	}
	if len(res.Commits) > 0 {
		if s := firstLine(res.Commits[0].Subject); s != "" {
			parts = append(parts, fmt.Sprintf("last commit %q", s))
		}
	}
	switch n := len(res.Changes); n {
	case 0:
	case 1:
		parts = append(parts, "1 file uncommitted")
	default:
		parts = append(parts, fmt.Sprintf("%d files uncommitted", n))
	}
	if res.LastNote != nil {
		if s := firstLine(res.LastNote.Title); s != "" {
			parts = append(parts, "note: "+s)
		}
	}
	if len(parts) == 0 {
		return legacyCrumb + quietSince.In(c.loc).Format("2 Jan 15:04")
	}
	return strings.Join(parts, crumbSep)
}
