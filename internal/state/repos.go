package state

import (
	"context"
	"database/sql"
	"slices"
	"time"
)

// Repo is a repo found by discovery.
type Repo struct {
	Path      string    `json:"path"`
	FirstSeen time.Time `json:"first_seen,omitzero"`
	Baseline  bool      `json:"baseline"` // found by the first scan
	Reviewed  bool      `json:"reviewed"` // the person has looked over the baseline
}

// RepoSync says what one discovery scan changed.
type RepoSync struct {
	First   bool     // the first scan ever: everything found is the baseline
	Added   []string // found now, not last time
	Removed []string // found last time, gone now
}

// SyncRepos records the repos a scan found and reports what changed. The
// first scan records a baseline and reports no changes, so a first run
// never floods the board.
func (d *DB) SyncRepos(ctx context.Context, found []string, at time.Time) (RepoSync, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return RepoSync{}, err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	var s RepoSync
	var done string
	switch err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'repos_baseline'").Scan(&done); err {
	case nil:
	case sql.ErrNoRows:
		s.First = true
	default:
		return RepoSync{}, err
	}

	present := map[string]bool{}
	rows, err := tx.QueryContext(ctx, "SELECT path FROM repos WHERE removed = 0")
	if err != nil {
		return RepoSync{}, err
	}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			_ = rows.Close()
			return RepoSync{}, err
		}
		present[p] = true
	}
	if err := rows.Close(); err != nil {
		return RepoSync{}, err
	}

	stampAt := at.UTC().Format(stamp)
	now := map[string]bool{}
	for _, p := range found {
		now[p] = true
		if present[p] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO repos (path, first_seen, baseline, reviewed, removed) VALUES (?, ?, ?, 0, 0)
			ON CONFLICT(path) DO UPDATE SET removed = 0`, p, stampAt, s.First); err != nil {
			return RepoSync{}, err
		}
		if !s.First {
			s.Added = append(s.Added, p)
		}
	}
	for p := range present {
		if now[p] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE repos SET removed = 1 WHERE path = ?", p); err != nil {
			return RepoSync{}, err
		}
		s.Removed = append(s.Removed, p)
	}
	if s.First {
		if _, err := tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES ('repos_baseline', ?)", stampAt); err != nil {
			return RepoSync{}, err
		}
	}
	slices.Sort(s.Added)
	slices.Sort(s.Removed)
	return s, tx.Commit()
}

// Repos lists the repos discovery currently knows, by path.
func (d *DB) Repos(ctx context.Context) ([]Repo, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT path, first_seen, baseline, reviewed FROM repos WHERE removed = 0 ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []Repo
	for rows.Next() {
		var r Repo
		var first string
		if err := rows.Scan(&r.Path, &first, &r.Baseline, &r.Reviewed); err != nil {
			return nil, err
		}
		r.FirstSeen, _ = time.Parse(stamp, first)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReviewRepos marks every known repo as looked over, which closes the
// first-scan review screen.
func (d *DB) ReviewRepos(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, "UPDATE repos SET reviewed = 1")
	return err
}
