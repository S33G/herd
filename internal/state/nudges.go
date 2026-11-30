package state

import (
	"context"
	"time"
)

// NudgeMark is what the person last did about an item's nudges.
type NudgeMark struct {
	SnoozedUntil time.Time
	DismissedAt  time.Time
}

// SnoozeNudge holds an item's nudges until a time.
func (d *DB) SnoozeNudge(ctx context.Context, id string, until time.Time) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO nudges (id, snoozed_until, dismissed_at) VALUES (?, ?, '')
		ON CONFLICT(id) DO UPDATE SET snoozed_until = excluded.snoozed_until`,
		id, until.UTC().Format(stamp))
	return err
}

// DismissNudge records a "later": no more nudges about the item until
// something happens on it.
func (d *DB) DismissNudge(ctx context.Context, id string, at time.Time) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO nudges (id, snoozed_until, dismissed_at) VALUES (?, '', ?)
		ON CONFLICT(id) DO UPDATE SET dismissed_at = excluded.dismissed_at`,
		id, at.UTC().Format(stamp))
	return err
}

// NudgeMarks returns every item's nudge mark by item ID.
func (d *DB) NudgeMarks(ctx context.Context) (map[string]NudgeMark, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id, snoozed_until, dismissed_at FROM nudges")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	out := map[string]NudgeMark{}
	for rows.Next() {
		var id, snoozed, dismissed string
		if err := rows.Scan(&id, &snoozed, &dismissed); err != nil {
			return nil, err
		}
		var m NudgeMark
		m.SnoozedUntil, _ = time.Parse(stamp, snoozed)
		m.DismissedAt, _ = time.Parse(stamp, dismissed)
		out[id] = m
	}
	return out, rows.Err()
}

// LogNudge records how a nudge was answered, for history and metrics.
func (d *DB) LogNudge(ctx context.Context, id, kind, answer string, at time.Time) error {
	_, err := d.db.ExecContext(ctx, "INSERT INTO nudge_log (id, kind, answer, at) VALUES (?, ?, ?, ?)",
		id, kind, answer, at.UTC().Format(stamp))
	return err
}

// NudgeCounts counts answered nudges by "kind/answer".
func (d *DB) NudgeCounts(ctx context.Context) (map[string]int, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT kind, answer, COUNT(*) FROM nudge_log GROUP BY kind, answer")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	out := map[string]int{}
	for rows.Next() {
		var kind, answer string
		var n int
		if err := rows.Scan(&kind, &answer, &n); err != nil {
			return nil, err
		}
		out[kind+"/"+answer] = n
	}
	return out, rows.Err()
}
