package state

import (
	"context"
	"time"
)

// AddAutoRecord remembers that Herd recorded an item for a detection. The
// key names the detection (its trigger, repo and branch), so the same
// thing is never recorded twice.
func (d *DB) AddAutoRecord(ctx context.Context, key, itemID string, at time.Time) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO auto_records (key, item, at) VALUES (?, ?, ?) ON CONFLICT(key) DO NOTHING`,
		key, itemID, at.UTC().Format(stamp))
	return err
}

// AutoKnown says whether a detection was recorded before, kept or
// dismissed.
func (d *DB) AutoKnown(ctx context.Context, key string) (bool, error) {
	var n int
	err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auto_records WHERE key = ?`, key).Scan(&n)
	return n > 0, err
}

// DismissAutoRecord marks the detections behind an item as dismissed. It
// reports whether the item was auto-recorded at all.
func (d *DB) DismissAutoRecord(ctx context.Context, itemID string, at time.Time) (bool, error) {
	res, err := d.db.ExecContext(ctx, `UPDATE auto_records SET dismissed_at = ? WHERE item = ?`,
		at.UTC().Format(stamp), itemID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// AutoDismissals counts the detections someone dismissed.
func (d *DB) AutoDismissals(ctx context.Context) (int, error) {
	var n int
	err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auto_records WHERE dismissed_at != ''`).Scan(&n)
	return n, err
}
