package state

import (
	"context"
	"time"
)

// RecordMergeFinish remembers that Herd moved a task to Done because its
// branch, at head, was merged. Herd acts on each branch head once per
// task, so a person who undoes the move or reopens the task isn't
// overruled by the same merge on the next sweep.
func (d *DB) RecordMergeFinish(ctx context.Context, id, branch, head string, at time.Time) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO merge_finishes (id, branch, head, at) VALUES (?, ?, ?, ?)`,
		id, branch, head, at.UTC().Format(stamp))
	return err
}

// FinishedByMerge says whether Herd already finished the task for its
// branch at this head.
func (d *DB) FinishedByMerge(ctx context.Context, id, branch, head string) (bool, error) {
	var n int
	err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM merge_finishes WHERE id = ? AND branch = ? AND head = ?`, id, branch, head).Scan(&n)
	return n > 0, err
}
