package core

import (
	"context"

	"herd/internal/board"
	"herd/internal/item"
)

// EntriesOf is Entries over items the caller already has: each with when
// it last saw activity. It lets a snapshot read the store once.
func (c *Core) EntriesOf(ctx context.Context, items []item.Item) ([]board.Entry, error) {
	act, err := c.state.AllActivity(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]board.Entry, len(items))
	for i, it := range items {
		out[i] = board.Entry{Item: it, LastActivity: lastActivity(it, act)}
	}
	return out, nil
}
