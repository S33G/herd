// Package index is Herd's SQLite search index over items. It is a cache:
// the item files are the truth, and Rebuild recreates the index from them.
package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"herd/internal/item"
	"herd/internal/lifecycle"
)

// schemaVersion changes whenever the tables change. A mismatch just means
// the index is rebuilt.
const schemaVersion = 1

const schema = `
CREATE TABLE IF NOT EXISTS items (
	id      TEXT PRIMARY KEY,
	type    TEXT NOT NULL,
	state   TEXT NOT NULL,
	repo    TEXT NOT NULL,
	spaces  TEXT NOT NULL,
	updated TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS items_fts USING fts5(
	id UNINDEXED, title, body, tags, tokenize = 'unicode61'
);
`

// Index is an open search index.
type Index struct {
	db *sql.DB
}

// Open opens or creates the index at path. An index from an older schema
// is emptied; the daemon rebuilds the index from the files on start.
func Open(path string) (*Index, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ix := &Index{db: db}
	if err := ix.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open index %s: %w", path, err)
	}
	return ix, nil
}

func (ix *Index) migrate() error {
	var v int
	if err := ix.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v != schemaVersion {
		if _, err := ix.db.Exec("DROP TABLE IF EXISTS items; DROP TABLE IF EXISTS items_fts;"); err != nil {
			return err
		}
	}
	if _, err := ix.db.Exec(schema); err != nil {
		return err
	}
	_, err := ix.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
	return err
}

// Close closes the index.
func (ix *Index) Close() error { return ix.db.Close() }

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Upsert adds or replaces one item.
func (ix *Index) Upsert(ctx context.Context, it item.Item) error {
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := upsert(ctx, tx, it); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func upsert(ctx context.Context, x execer, it item.Item) error {
	id := it.ID.String()
	if err := remove(ctx, x, id); err != nil {
		return err
	}
	spaces := "|" + strings.Join(it.Spaces, "|") + "|"
	if _, err := x.ExecContext(ctx,
		"INSERT INTO items (id, type, state, repo, spaces, updated) VALUES (?, ?, ?, ?, ?, ?)",
		id, string(it.Type), string(it.State), it.Links["repo"], spaces, it.Updated.UTC().Format("2006-01-02T15:04:05Z"),
	); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, "INSERT INTO items_fts (id, title, body, tags) VALUES (?, ?, ?, ?)",
		id, it.Title, it.Body, strings.Join(it.Tags, " "))
	return err
}

func remove(ctx context.Context, x execer, id string) error {
	if _, err := x.ExecContext(ctx, "DELETE FROM items WHERE id = ?", id); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, "DELETE FROM items_fts WHERE id = ?", id)
	return err
}

// Delete removes one item. Removing an item that isn't there is not an error.
func (ix *Index) Delete(ctx context.Context, id ulid.ULID) error {
	return remove(ctx, ix.db, id.String())
}

// Rebuild replaces the whole index with items.
func (ix *Index) Rebuild(ctx context.Context, items []item.Item) error {
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM items; DELETE FROM items_fts;"); err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, it := range items {
		if err := upsert(ctx, tx, it); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// Query is a search. Empty fields don't filter.
type Query struct {
	Text   string
	Type   item.Type
	States []lifecycle.State
	Space  string
	Repo   string
	Limit  int
}

// Search returns matching item IDs, best match first when Text is set and
// most recently updated first otherwise.
func (ix *Index) Search(ctx context.Context, q Query) ([]ulid.ULID, error) {
	var (
		where []string
		args  []any
	)
	from := "items i"
	order := "i.updated DESC, i.id DESC"
	if match := ftsQuery(q.Text); match != "" {
		from = "items_fts f JOIN items i ON i.id = f.id"
		where = append(where, "items_fts MATCH ?")
		args = append(args, match)
		// Title matches weigh most, then tags, then body.
		order = "bm25(items_fts, 0, 10.0, 1.0, 5.0), i.updated DESC"
	}
	if q.Type != "" {
		where = append(where, "i.type = ?")
		args = append(args, string(q.Type))
	}
	if len(q.States) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(q.States)), ",")
		where = append(where, "i.state IN ("+ph+")")
		for _, s := range q.States {
			args = append(args, string(s))
		}
	}
	if q.Space != "" {
		where = append(where, "i.spaces LIKE ?")
		args = append(args, "%|"+q.Space+"|%")
	}
	if q.Repo != "" {
		where = append(where, "i.repo = ?")
		args = append(args, q.Repo)
	}
	stmt := "SELECT i.id FROM " + from //nolint:gosec // only fixed fragments are joined; values are bound
	if len(where) > 0 {
		stmt += " WHERE " + strings.Join(where, " AND ") //nolint:gosec // fixed fragments, bound values
	}
	stmt += " ORDER BY " + order
	if q.Limit > 0 {
		stmt += " LIMIT ?"
		args = append(args, q.Limit)
	}
	rows, err := ix.db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []ulid.ULID
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		id, err := ulid.Parse(s)
		if err != nil {
			return nil, errors.Join(errors.New("corrupt index, rebuild it"), err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ftsQuery turns what someone typed into a safe FTS5 query: each word
// becomes a quoted prefix term, and all must match.
func ftsQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	terms := make([]string, 0, len(words))
	for _, w := range words {
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " ")
}
