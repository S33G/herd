package state

import (
	"context"
	"time"
)

// Timebox is a running or paused time box on a task.
type Timebox struct {
	ID      string        `json:"id"`      // the task's ID
	Budget  time.Duration `json:"budget"`  // the whole box, extensions included
	Used    time.Duration `json:"used"`    // time used before the current run
	Started time.Time     `json:"started"` // when the current run began; zero while paused
}

// Running says whether the box's clock is going.
func (b Timebox) Running() bool { return !b.Started.IsZero() }

// Remaining is the time left at now; below zero once time's up.
func (b Timebox) Remaining(now time.Time) time.Duration {
	left := b.Budget - b.Used
	if b.Running() {
		left -= now.Sub(b.Started)
	}
	return left
}

// EndsAt is when a running box runs out.
func (b Timebox) EndsAt() time.Time { return b.Started.Add(b.Budget - b.Used) }

// Pause stops the clock at now.
func (b Timebox) Pause(now time.Time) Timebox {
	if b.Running() {
		b.Used += now.Sub(b.Started)
		b.Started = time.Time{}
	}
	return b
}

// Resume starts the clock again at now.
func (b Timebox) Resume(now time.Time) Timebox {
	if !b.Running() {
		b.Started = now
	}
	return b
}

// PutTimebox saves a time box, replacing any on the same task.
func (d *DB) PutTimebox(ctx context.Context, b Timebox) error {
	started := ""
	if b.Running() {
		started = b.Started.UTC().Format(stamp)
	}
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO timeboxes (id, budget, used, started) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET budget = excluded.budget, used = excluded.used, started = excluded.started`,
		b.ID, int64(b.Budget), int64(b.Used), started)
	return err
}

// Timeboxes lists every time box, by task ID.
func (d *DB) Timeboxes(ctx context.Context) ([]Timebox, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id, budget, used, started FROM timeboxes ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Timebox
	for rows.Next() {
		var b Timebox
		var budget, used int64
		var started string
		if err := rows.Scan(&b.ID, &budget, &used, &started); err != nil {
			return nil, err
		}
		b.Budget, b.Used = time.Duration(budget), time.Duration(used)
		b.Started, _ = time.Parse(stamp, started)
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteTimebox removes a task's time box.
func (d *DB) DeleteTimebox(ctx context.Context, id string) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM timeboxes WHERE id = ?", id)
	return err
}
