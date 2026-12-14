package state

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// MeshRecord is what the mesh knows about one ~/.herd item: its clock
// stamp, the body it was last agreed on, a checksum of the file as last
// seen, whether it was deleted, and a body kept from a conflicting edit.
// Seen lists checksums of the bodies this copy descends from, oldest
// first. Seq orders changes on this machine, for peers pulling what's new.
type MeshRecord struct {
	ID        string
	Stamp     string
	Base      string
	Sum       string
	Gone      bool
	Other     string
	OtherFrom string
	Seen      []string
	Seq       int64
}

const meshCols = "id, stamp, base, sum, gone, other, other_from, seen, seq"

func scanMesh(s interface{ Scan(...any) error }) (MeshRecord, error) {
	var r MeshRecord
	var gone int
	var seen string
	err := s.Scan(&r.ID, &r.Stamp, &r.Base, &r.Sum, &gone, &r.Other, &r.OtherFrom, &seen, &r.Seq)
	r.Gone = gone != 0
	r.Seen = strings.Fields(seen)
	return r, err
}

// MeshItem returns an item's mesh record.
func (d *DB) MeshItem(ctx context.Context, id string) (MeshRecord, bool, error) {
	r, err := scanMesh(d.db.QueryRowContext(ctx, "SELECT "+meshCols+" FROM mesh_items WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return MeshRecord{}, false, nil
	}
	return r, err == nil, err
}

// MeshItems returns every mesh record by item ID.
func (d *DB) MeshItems(ctx context.Context) (map[string]MeshRecord, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+meshCols+" FROM mesh_items")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	out := map[string]MeshRecord{}
	for rows.Next() {
		r, err := scanMesh(rows)
		if err != nil {
			return nil, err
		}
		out[r.ID] = r
	}
	return out, rows.Err()
}

// PutMeshItem records an item's mesh state as the newest change.
func (d *DB) PutMeshItem(ctx context.Context, r MeshRecord) error {
	gone := 0
	if r.Gone {
		gone = 1
	}
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO mesh_items (`+meshCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM mesh_items))
		ON CONFLICT(id) DO UPDATE SET stamp = excluded.stamp, base = excluded.base, sum = excluded.sum,
			gone = excluded.gone, other = excluded.other, other_from = excluded.other_from, seen = excluded.seen,
			seq = excluded.seq`,
		r.ID, r.Stamp, r.Base, r.Sum, gone, r.Other, r.OtherFrom, strings.Join(r.Seen, " "))
	return err
}

// MeshChanges returns up to limit records changed after seq, oldest first.
func (d *DB) MeshChanges(ctx context.Context, after int64, limit int) ([]MeshRecord, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+meshCols+" FROM mesh_items WHERE seq > ? ORDER BY seq LIMIT ?", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []MeshRecord
	for rows.Next() {
		r, err := scanMesh(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MeshPeer is how syncing with one peer went: how far through its changes
// this machine has read, and the last success and failure.
type MeshPeer struct {
	Name   string
	Cursor int64
	OKAt   time.Time
	Err    string
	ErrAt  time.Time
}

// MeshPeer returns a peer's sync state; a peer never synced has a zero one.
func (d *DB) MeshPeer(ctx context.Context, name string) (MeshPeer, error) {
	p := MeshPeer{Name: name}
	var ok, errAt string
	err := d.db.QueryRowContext(ctx, "SELECT cursor, ok_at, err, err_at FROM mesh_peers WHERE name = ?", name).
		Scan(&p.Cursor, &ok, &p.Err, &errAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	p.OKAt, _ = time.Parse(stamp, ok)
	p.ErrAt, _ = time.Parse(stamp, errAt)
	return p, err
}

// MeshPeers returns every peer's sync state.
func (d *DB) MeshPeers(ctx context.Context) ([]MeshPeer, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT name, cursor, ok_at, err, err_at FROM mesh_peers ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []MeshPeer
	for rows.Next() {
		var p MeshPeer
		var ok, errAt string
		if err := rows.Scan(&p.Name, &p.Cursor, &ok, &p.Err, &errAt); err != nil {
			return nil, err
		}
		p.OKAt, _ = time.Parse(stamp, ok)
		p.ErrAt, _ = time.Parse(stamp, errAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetMeshPeer records a peer's sync state.
func (d *DB) SetMeshPeer(ctx context.Context, p MeshPeer) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO mesh_peers (name, cursor, ok_at, err, err_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET cursor = excluded.cursor, ok_at = excluded.ok_at,
			err = excluded.err, err_at = excluded.err_at`,
		p.Name, p.Cursor, fmtTime(p.OKAt), p.Err, fmtTime(p.ErrAt))
	return err
}

// MeshReport is the last repo state report a machine sent.
type MeshReport struct {
	Data string
	At   time.Time
}

// SetMeshReport keeps a machine's latest repo state report.
func (d *DB) SetMeshReport(ctx context.Context, node, data string, at time.Time) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO mesh_reports (node, data, at) VALUES (?, ?, ?)
		ON CONFLICT(node) DO UPDATE SET data = excluded.data, at = excluded.at`,
		node, data, fmtTime(at))
	return err
}

// MeshReports returns each machine's latest repo state report.
func (d *DB) MeshReports(ctx context.Context) (map[string]MeshReport, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT node, data, at FROM mesh_reports")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	out := map[string]MeshReport{}
	for rows.Next() {
		var node, at string
		var r MeshReport
		if err := rows.Scan(&node, &r.Data, &at); err != nil {
			return nil, err
		}
		r.At, _ = time.Parse(stamp, at)
		out[node] = r
	}
	return out, rows.Err()
}

// MergeNudge folds in another machine's nudge mark, keeping the later
// snooze and the later dismissal.
func (d *DB) MergeNudge(ctx context.Context, id string, m NudgeMark) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO nudges (id, snoozed_until, dismissed_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			snoozed_until = MAX(nudges.snoozed_until, excluded.snoozed_until),
			dismissed_at = MAX(nudges.dismissed_at, excluded.dismissed_at)`,
		id, fmtTime(m.SnoozedUntil), fmtTime(m.DismissedAt))
	return err
}

// fmtTime writes a time as stored, or "" for the zero time.
func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(stamp)
}
