package state

import (
	"context"
	"database/sql"
	"errors"
)

// bookmarkPrefix keeps sources' bookmarks apart from Herd's own meta keys.
const bookmarkPrefix = "bookmark:"

// Bookmark returns where a source got to under key, or "" the first time.
func (d *DB) Bookmark(ctx context.Context, key string) (string, error) {
	var v string
	err := d.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, bookmarkPrefix+key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetBookmark records where a source got to, so a restart carries on
// from there instead of counting the same work twice.
func (d *DB) SetBookmark(ctx context.Context, key, value string) error {
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		bookmarkPrefix+key, value)
	return err
}
