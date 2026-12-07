package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Report is what a tool last reported for one of its plans or notes: the
// item Herd keeps it in, and a checksum of what Herd wrote, so a person's
// later edit can be told apart and kept.
type Report struct {
	Tool string
	Key  string // the tool's own name for the plan or note
	Item string
	Sum  string
	At   time.Time
}

// SetToolReport records, or replaces, a tool's report.
func (d *DB) SetToolReport(ctx context.Context, r Report) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO tool_reports (tool, key, item, sum, at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(tool, key) DO UPDATE SET item = excluded.item, sum = excluded.sum, at = excluded.at`,
		r.Tool, r.Key, r.Item, r.Sum, r.At.UTC().Format(stamp))
	return err
}

// ToolReport returns a tool's last report under a key.
func (d *DB) ToolReport(ctx context.Context, tool, key string) (Report, bool, error) {
	r := Report{Tool: tool, Key: key}
	var at string
	err := d.db.QueryRowContext(ctx, `SELECT item, sum, at FROM tool_reports WHERE tool = ? AND key = ?`, tool, key).
		Scan(&r.Item, &r.Sum, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, false, nil
	}
	if err != nil {
		return Report{}, false, err
	}
	r.At, err = time.Parse(stamp, at)
	return r, err == nil, err
}
