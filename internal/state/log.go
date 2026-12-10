package state

import (
	"context"
	"database/sql"
	"time"
)

// Work is one piece of outside work, such as a commit or an AI session,
// kept for the Friday recap.
type Work struct {
	At      time.Time `json:"at"`
	Item    string    `json:"item,omitempty"` // the task it was linked to, if any
	Repo    string    `json:"repo,omitempty"`
	Kind    string    `json:"kind"`
	Tool    string    `json:"tool,omitempty"` // the AI tool, for sessions
	Added   int       `json:"added,omitempty"`
	Removed int       `json:"removed,omitempty"`
	Tokens  int64     `json:"tokens,omitempty"`
}

// Move is a task going from one state to another.
type Move struct {
	At   time.Time `json:"at"`
	Item string    `json:"item"`
	From string    `json:"from"`
	To   string    `json:"to"`
}

// LogWork keeps a piece of work.
func (d *DB) LogWork(ctx context.Context, w Work) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO work_log (at, item, repo, kind, tool, added, removed, tokens) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		w.At.UTC().Format(stamp), w.Item, w.Repo, w.Kind, w.Tool, w.Added, w.Removed, w.Tokens)
	return err
}

// Work returns the work done in [from, to), oldest first.
func (d *DB) Work(ctx context.Context, from, to time.Time) ([]Work, error) {
	rows, err := d.window(ctx, `SELECT at, item, repo, kind, tool, added, removed, tokens FROM work_log`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Work
	for rows.Next() {
		var w Work
		var at string
		if err := rows.Scan(&at, &w.Item, &w.Repo, &w.Kind, &w.Tool, &w.Added, &w.Removed, &w.Tokens); err != nil {
			return nil, err
		}
		if w.At, err = time.Parse(stamp, at); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// LogState keeps a move.
func (d *DB) LogMove(ctx context.Context, c Move) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO state_log (at, item, from_state, to_state) VALUES (?, ?, ?, ?)`,
		c.At.UTC().Format(stamp), c.Item, c.From, c.To)
	return err
}

// Moves returns the moves in [from, to), oldest first.
func (d *DB) Moves(ctx context.Context, from, to time.Time) ([]Move, error) {
	rows, err := d.window(ctx, `SELECT at, item, from_state, to_state FROM state_log`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Move
	for rows.Next() {
		var c Move
		var at string
		if err := rows.Scan(&at, &c.Item, &c.From, &c.To); err != nil {
			return nil, err
		}
		if c.At, err = time.Parse(stamp, at); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// window runs a log query for rows in [from, to), oldest first. Stamps
// are fixed-width UTC, so they compare as text.
func (d *DB) window(ctx context.Context, query string, from, to time.Time) (*sql.Rows, error) {
	return d.db.QueryContext(ctx, query+` WHERE at >= ? AND at < ? ORDER BY at, rowid`,
		from.UTC().Format(stamp), to.UTC().Format(stamp))
}

// Total is the work log summed for one kind and tool.
type Total struct {
	Kind    string `json:"kind"`
	Tool    string `json:"tool,omitempty"`
	Count   int    `json:"count"`
	Added   int64  `json:"added,omitempty"`
	Removed int64  `json:"removed,omitempty"`
	Tokens  int64  `json:"tokens,omitempty"`
}

// WorkTotals sums the whole work log by kind and tool, in that order.
func (d *DB) WorkTotals(ctx context.Context) ([]Total, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT kind, tool, COUNT(*), SUM(added), SUM(removed), SUM(tokens)
		FROM work_log GROUP BY kind, tool ORDER BY kind, tool`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Total
	for rows.Next() {
		var t Total
		if err := rows.Scan(&t.Kind, &t.Tool, &t.Count, &t.Added, &t.Removed, &t.Tokens); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
