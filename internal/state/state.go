// Package state keeps the history Herd can't rebuild from item files:
// when each item last saw activity, sweeps that can be undone, and later
// nudge, snooze and dismissal history. It lives in ~/.herd/state.
package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"herd/internal/lifecycle"
)

const stamp = "2006-01-02T15:04:05.000000000Z07:00"

var migrations = []string{
	`CREATE TABLE activity (id TEXT PRIMARY KEY, at TEXT NOT NULL, source TEXT NOT NULL);
	 CREATE TABLE sweeps (id TEXT PRIMARY KEY, prev TEXT NOT NULL, at TEXT NOT NULL);`,
	`CREATE TABLE loose_ends (id TEXT PRIMARY KEY, kind TEXT NOT NULL, repo TEXT NOT NULL, branch TEXT NOT NULL,
		worktree TEXT NOT NULL, commit_hash TEXT NOT NULL, subject TEXT NOT NULL, first_at TEXT NOT NULL, at TEXT NOT NULL,
		count INTEGER NOT NULL, dismissed INTEGER NOT NULL);`,
	`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	 CREATE TABLE repos (path TEXT PRIMARY KEY, first_seen TEXT NOT NULL, baseline INTEGER NOT NULL,
		reviewed INTEGER NOT NULL, removed INTEGER NOT NULL);`,
	`CREATE TABLE nudges (id TEXT PRIMARY KEY, snoozed_until TEXT NOT NULL, dismissed_at TEXT NOT NULL);
	 CREATE TABLE nudge_log (id TEXT NOT NULL, kind TEXT NOT NULL, answer TEXT NOT NULL, at TEXT NOT NULL);`,
	`CREATE TABLE timeboxes (id TEXT PRIMARY KEY, budget INTEGER NOT NULL, used INTEGER NOT NULL, started TEXT NOT NULL);`,
	`CREATE TABLE auto_records (key TEXT PRIMARY KEY, item TEXT NOT NULL, at TEXT NOT NULL, dismissed_at TEXT NOT NULL DEFAULT '');
	 CREATE INDEX auto_records_item ON auto_records (item);`,
	`CREATE TABLE work_log (at TEXT NOT NULL, item TEXT NOT NULL, repo TEXT NOT NULL, kind TEXT NOT NULL,
	   tool TEXT NOT NULL, added INTEGER NOT NULL, removed INTEGER NOT NULL, tokens INTEGER NOT NULL);
	 CREATE INDEX work_log_at ON work_log (at);
	 CREATE TABLE state_log (at TEXT NOT NULL, item TEXT NOT NULL, from_state TEXT NOT NULL, to_state TEXT NOT NULL);
	 CREATE INDEX state_log_at ON state_log (at);`,
	`CREATE TABLE tool_reports (tool TEXT NOT NULL, key TEXT NOT NULL, item TEXT NOT NULL, sum TEXT NOT NULL,
	   at TEXT NOT NULL, PRIMARY KEY (tool, key));`,
	`CREATE TABLE mesh_items (id TEXT PRIMARY KEY, stamp TEXT NOT NULL, base TEXT NOT NULL, sum TEXT NOT NULL,
	   gone INTEGER NOT NULL, other TEXT NOT NULL, other_from TEXT NOT NULL, seq INTEGER NOT NULL);
	 CREATE INDEX mesh_items_seq ON mesh_items (seq);
	 CREATE TABLE mesh_peers (name TEXT PRIMARY KEY, cursor INTEGER NOT NULL, ok_at TEXT NOT NULL,
	   err TEXT NOT NULL, err_at TEXT NOT NULL);
	 CREATE TABLE mesh_reports (node TEXT PRIMARY KEY, data TEXT NOT NULL, at TEXT NOT NULL);`,
	`ALTER TABLE mesh_items ADD COLUMN seen TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE sweeps ADD COLUMN moved_to TEXT NOT NULL DEFAULT 'going_cold';
	 CREATE TABLE auto_breadcrumbs (id TEXT PRIMARY KEY, text TEXT NOT NULL, at TEXT NOT NULL);`,
	`CREATE TABLE merge_finishes (id TEXT NOT NULL, branch TEXT NOT NULL, head TEXT NOT NULL, at TEXT NOT NULL,
	   PRIMARY KEY (id, branch, head));`,
}

// DB is the open state database.
type DB struct{ db *sql.DB }

// Open opens or creates the state database at path, applying any new
// migrations. Migrations only ever add; history is never thrown away.
func Open(path string) (*DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		_ = db.Close()
		return nil, err
	}
	if v > len(migrations) {
		_ = db.Close()
		return nil, fmt.Errorf("%s is from a newer Herd (schema %d)", path, v)
	}
	for i := v; i < len(migrations); i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("migrate state to %d: %w", i+1, err)
		}
		if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return &DB{db: db}, nil
}

// Close closes the database.
func (d *DB) Close() error { return d.db.Close() }

// Touch records activity on an item, keeping the latest time.
func (d *DB) Touch(ctx context.Context, id string, at time.Time, source string) error {
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO activity (id, at, source) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET at = excluded.at, source = excluded.source
		WHERE excluded.at > activity.at`,
		id, at.UTC().Format(stamp), source)
	return err
}

// LastActivity returns when an item last saw activity.
func (d *DB) LastActivity(ctx context.Context, id string) (time.Time, bool, error) {
	var s string
	err := d.db.QueryRowContext(ctx, "SELECT at FROM activity WHERE id = ?", id).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	t, err := time.Parse(stamp, s)
	return t, err == nil, err
}

// AllActivity returns every item's last activity.
func (d *DB) AllActivity(ctx context.Context) (map[string]time.Time, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT id, at FROM activity")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	out := map[string]time.Time{}
	for rows.Next() {
		var id, s string
		if err := rows.Scan(&id, &s); err != nil {
			return nil, err
		}
		if t, err := time.Parse(stamp, s); err == nil {
			out[id] = t
		}
	}
	return out, rows.Err()
}

// RecordSweep remembers the state a sweep moved an item out of, so it can
// be undone. A sweep always moves to Going cold.
func (d *DB) RecordSweep(ctx context.Context, id string, prev lifecycle.State, at time.Time) error {
	return d.RecordAutoMove(ctx, id, prev, lifecycle.GoingCold, at)
}

// AutoMove is a move Herd made by itself, such as a sweep or a task
// started by a commit, which a person can undo once.
type AutoMove struct {
	From lifecycle.State
	To   lifecycle.State
}

// RecordAutoMove remembers a move Herd made on its own, replacing any
// earlier one for the item, so it can be undone.
func (d *DB) RecordAutoMove(ctx context.Context, id string, from, to lifecycle.State, at time.Time) error {
	_, err := d.db.ExecContext(ctx, "INSERT OR REPLACE INTO sweeps (id, prev, moved_to, at) VALUES (?, ?, ?, ?)",
		id, string(from), string(to), at.UTC().Format(stamp))
	return err
}

// TakeSweep returns and forgets the state an item was swept from.
func (d *DB) TakeSweep(ctx context.Context, id string) (lifecycle.State, bool, error) {
	m, ok, err := d.TakeAutoMove(ctx, id)
	return m.From, ok, err
}

// TakeAutoMove returns and forgets the last move Herd made on its own.
func (d *DB) TakeAutoMove(ctx context.Context, id string) (AutoMove, bool, error) {
	var from, to string
	err := d.db.QueryRowContext(ctx, "DELETE FROM sweeps WHERE id = ? RETURNING prev, moved_to", id).Scan(&from, &to)
	if errors.Is(err, sql.ErrNoRows) {
		return AutoMove{}, false, nil
	}
	if err != nil {
		return AutoMove{}, false, err
	}
	return AutoMove{From: lifecycle.State(from), To: lifecycle.State(to)}, true, nil
}

// SetAutoBreadcrumb remembers the breadcrumb Herd last wrote on an item.
// A breadcrumb that still matches it was Herd's, so Herd may refresh it; a
// different one was written by a person and is left alone.
func (d *DB) SetAutoBreadcrumb(ctx context.Context, id, text string, at time.Time) error {
	_, err := d.db.ExecContext(ctx, "INSERT OR REPLACE INTO auto_breadcrumbs (id, text, at) VALUES (?, ?, ?)",
		id, text, at.UTC().Format(stamp))
	return err
}

// AutoBreadcrumb returns the breadcrumb Herd last wrote on an item.
func (d *DB) AutoBreadcrumb(ctx context.Context, id string) (string, bool, error) {
	var text string
	err := d.db.QueryRowContext(ctx, "SELECT text FROM auto_breadcrumbs WHERE id = ?", id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

// LooseEnd is work Herd saw but couldn't link to a task. Work on the same
// repo and branch is grouped into one loose end.
type LooseEnd struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // the latest event's kind
	Repo     string    `json:"repo"`
	Branch   string    `json:"branch,omitempty"`
	Worktree string    `json:"worktree,omitempty"`
	Commit   string    `json:"commit,omitempty"`
	Subject  string    `json:"subject,omitempty"`
	First    time.Time `json:"first"`
	At       time.Time `json:"at"` // the latest event
	Count    int       `json:"count"`
	// Key, when set, names the loose end in place of its branch. Leftovers
	// such as old stashes use it; it is only read when the loose end is added.
	Key string `json:"-"`
}

// LooseEndID is the stable short ID of the loose end for a repo and branch.
func LooseEndID(repo, branch string) string {
	sum := sha256.Sum256([]byte(repo + "\x00" + branch))
	return hex.EncodeToString(sum[:])[:10]
}

// LooseEndKeyID is the stable short ID of a loose end named by a key.
func LooseEndKeyID(repo, key string) string {
	return LooseEndID(repo, "\x01"+key)
}

func (le LooseEnd) id() string {
	if le.Key != "" {
		return LooseEndKeyID(le.Repo, le.Key)
	}
	return LooseEndID(le.Repo, le.Branch)
}

// SyncLeftovers makes the repo's loose ends of the given kinds match les:
// new ones are added, ones still there keep their place (and stay
// dismissed if they were), and ones whose work has gone are deleted. It
// returns the IDs it added.
func (d *DB) SyncLeftovers(ctx context.Context, repo string, kinds []string, les []LooseEnd) ([]string, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	want := map[string]bool{}
	var added []string
	for _, le := range les {
		le.Repo = repo
		id := le.id()
		want[id] = true
		at := le.At.UTC().Format(stamp)
		res, err := tx.ExecContext(ctx, `
			INSERT INTO loose_ends (id, kind, repo, branch, worktree, commit_hash, subject, first_at, at, count, dismissed)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0)
			ON CONFLICT(id) DO NOTHING`,
			id, le.Kind, repo, le.Branch, le.Worktree, le.Commit, le.Subject, at, at)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added = append(added, id)
			continue
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE loose_ends SET kind = ?, branch = ?, worktree = ?, commit_hash = ?, subject = ?, at = ? WHERE id = ?",
			le.Kind, le.Branch, le.Worktree, le.Commit, le.Subject, at, id); err != nil {
			return nil, err
		}
	}

	rows, err := tx.QueryContext(ctx, "SELECT id, kind FROM loose_ends WHERE repo = ?", repo)
	if err != nil {
		return nil, err
	}
	isKind := map[string]bool{}
	for _, k := range kinds {
		isKind[k] = true
	}
	var gone []string
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			rows.Close() //nolint:errcheck,gosec // already failing
			return nil, err
		}
		if isKind[kind] && !want[id] {
			gone = append(gone, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close() //nolint:errcheck,gosec // already failing
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, id := range gone {
		if _, err := tx.ExecContext(ctx, "DELETE FROM loose_ends WHERE id = ?", id); err != nil {
			return nil, err
		}
	}
	return added, tx.Commit()
}

// AddLooseEnd records an unlinked event, folding it into the loose end for
// its repo and branch. A dismissed loose end stays dismissed.
func (d *DB) AddLooseEnd(ctx context.Context, le LooseEnd) error {
	at := le.At.UTC().Format(stamp)
	_, err := d.db.ExecContext(ctx, `
		INSERT INTO loose_ends (id, kind, repo, branch, worktree, commit_hash, subject, first_at, at, count, dismissed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0)
		ON CONFLICT(id) DO UPDATE SET
			kind = excluded.kind,
			worktree = CASE WHEN excluded.worktree != '' THEN excluded.worktree ELSE loose_ends.worktree END,
			commit_hash = CASE WHEN excluded.commit_hash != '' THEN excluded.commit_hash ELSE loose_ends.commit_hash END,
			subject = CASE WHEN excluded.subject != '' THEN excluded.subject ELSE loose_ends.subject END,
			at = MAX(loose_ends.at, excluded.at),
			count = loose_ends.count + 1`,
		le.id(), le.Kind, le.Repo, le.Branch, le.Worktree, le.Commit, le.Subject, at, at)
	return err
}

const looseCols = "id, kind, repo, branch, worktree, commit_hash, subject, first_at, at, count"

// LooseEnds lists the loose ends not dismissed, newest first.
func (d *DB) LooseEnds(ctx context.Context) ([]LooseEnd, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT "+looseCols+" FROM loose_ends WHERE dismissed = 0 ORDER BY at DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []LooseEnd
	for rows.Next() {
		le, err := scanLoose(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, le)
	}
	return out, rows.Err()
}

// LooseEndByID returns one loose end, dismissed or not.
func (d *DB) LooseEndByID(ctx context.Context, id string) (LooseEnd, bool, error) {
	le, err := scanLoose(d.db.QueryRowContext(ctx, "SELECT "+looseCols+" FROM loose_ends WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return LooseEnd{}, false, nil
	}
	return le, err == nil, err
}

// DismissLooseEnd hides a loose end for good. It reports whether there was
// one to dismiss.
func (d *DB) DismissLooseEnd(ctx context.Context, id string) (bool, error) {
	res, err := d.db.ExecContext(ctx, "UPDATE loose_ends SET dismissed = 1 WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DismissLooseEndsByRepo hides every open loose end for repo (matching with
// or without a trailing slash) and returns how many were dismissed.
func (d *DB) DismissLooseEndsByRepo(ctx context.Context, repo string) (int, error) {
	clean := strings.TrimRight(strings.TrimSpace(repo), "/\\")
	res, err := d.db.ExecContext(ctx,
		"UPDATE loose_ends SET dismissed = 1 WHERE dismissed = 0 AND rtrim(repo, '/\\') = ?",
		clean,
	)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ClearLooseEnd forgets the loose end for a repo and branch, once its work
// is linked to a task.
func (d *DB) ClearLooseEnd(ctx context.Context, repo, branch string) error {
	_, err := d.db.ExecContext(ctx, "DELETE FROM loose_ends WHERE id = ?", LooseEndID(repo, branch))
	return err
}

type scanner interface{ Scan(dest ...any) error }

func scanLoose(s scanner) (LooseEnd, error) {
	var le LooseEnd
	var first, at string
	if err := s.Scan(&le.ID, &le.Kind, &le.Repo, &le.Branch, &le.Worktree, &le.Commit, &le.Subject, &first, &at, &le.Count); err != nil {
		return le, err
	}
	le.First, _ = time.Parse(stamp, first)
	le.At, _ = time.Parse(stamp, at)
	return le, nil
}
