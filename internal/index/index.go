// Package index is Herd's SQLite search index over items. It is a cache:
// the item files are the truth, and Rebuild recreates the index from them.
package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"herd/internal/display"
	"herd/internal/item"
	"herd/internal/lifecycle"
)

// schemaVersion changes whenever the tables change. A mismatch just means
// the index is rebuilt.
const schemaVersion = 2

const schema = `
CREATE TABLE IF NOT EXISTS items (
	id       TEXT PRIMARY KEY,
	short_id TEXT NOT NULL,
	type     TEXT NOT NULL,
	state    TEXT NOT NULL,
	repo     TEXT NOT NULL,
	project  TEXT NOT NULL,
	branch   TEXT NOT NULL,
	spaces   TEXT NOT NULL,
	tags     TEXT NOT NULL,
	author   TEXT NOT NULL,
	origin   TEXT NOT NULL,
	is_plan  INTEGER NOT NULL,
	pinned   INTEGER NOT NULL,
	haystack TEXT NOT NULL,
	updated  TEXT NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS items_fts USING fts5(
	id UNINDEXED, title, body, tags, tokenize = 'unicode61'
);
CREATE VIRTUAL TABLE IF NOT EXISTS items_all_fts USING fts5(
	id UNINDEXED, title, meta, tags, body, tokenize = 'unicode61'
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
		if _, err := ix.db.Exec("DROP TABLE IF EXISTS items; DROP TABLE IF EXISTS items_fts; DROP TABLE IF EXISTS items_all_fts;"); err != nil {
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
	repo := it.Links["repo"]
	project := ""
	if repo != "" {
		project = display.ProjectName(repo)
	}
	branch := it.Links["branch"]
	spaces := "|" + strings.Join(it.Spaces, "|") + "|"
	tagsPipe := "|" + strings.Join(it.Tags, "|") + "|"
	tagsText := strings.Join(it.Tags, " ")
	meta := buildMeta(it, project)
	haystack := strings.ToLower(strings.Join([]string{it.Title, meta, tagsText, it.Body}, "\n"))
	isPlan := 0
	if it.IsPlan() {
		isPlan = 1
	}
	pinned := 0
	if it.Pinned {
		pinned = 1
	}
	if _, err := x.ExecContext(ctx,
		`INSERT INTO items
			(id, short_id, type, state, repo, project, branch, spaces, tags, author, origin, is_plan, pinned, haystack, updated)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, it.ShortID(), string(it.Type), string(it.State), repo, project, branch,
		spaces, tagsPipe, it.Author, string(it.Origin), isPlan, pinned, haystack,
		it.Updated.UTC().Format("2006-01-02T15:04:05Z"),
	); err != nil {
		return err
	}
	if _, err := x.ExecContext(ctx,
		"INSERT INTO items_fts (id, title, body, tags) VALUES (?, ?, ?, ?)",
		id, it.Title, it.Body, tagsText,
	); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx,
		"INSERT INTO items_all_fts (id, title, meta, tags, body) VALUES (?, ?, ?, ?, ?)",
		id, it.Title, meta, tagsText, it.Body,
	)
	return err
}

func buildMeta(it item.Item, project string) string {
	parts := make([]string, 0, 8+len(it.Links))
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	add(it.ShortID())
	add(project)
	if len(it.Links) > 0 {
		keys := make([]string, 0, len(it.Links))
		for k := range it.Links {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			add(it.Links[k])
		}
	}
	add(it.Breadcrumb)
	add(it.Author)
	add(strings.Join(it.Spaces, " "))
	if it.State != "" {
		add(string(it.State))
		add(strings.ReplaceAll(string(it.State), "_", " "))
	}
	return strings.Join(parts, " ")
}

func remove(ctx context.Context, x execer, id string) error {
	if _, err := x.ExecContext(ctx, "DELETE FROM items WHERE id = ?", id); err != nil {
		return err
	}
	if _, err := x.ExecContext(ctx, "DELETE FROM items_fts WHERE id = ?", id); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, "DELETE FROM items_all_fts WHERE id = ?", id)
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
	if _, err := tx.ExecContext(ctx, "DELETE FROM items; DELETE FROM items_fts; DELETE FROM items_all_fts;"); err != nil {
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

// Search returns matching item IDs, best match first when free text is set
// and most recently updated first otherwise. Text may contain inline filters
// such as repo:, project:, branch:, state:, type:, space:, tag:/#, by:/author:,
// and is:plan|pinned|auto|manual|open|done|parked|task|note.
func (ix *Index) Search(ctx context.Context, q Query) ([]ulid.ULID, error) {
	parsed := parseQuery(q.Text)
	baseWhere, baseArgs := buildFilterSQL(q, parsed)

	// No free-text terms: run structured filter query directly.
	if len(parsed.terms) == 0 {
		return ix.runIDQuery(ctx, "items i", baseWhere, baseArgs, "i.updated DESC, i.id DESC", q.Limit)
	}

	// 1. Ranked FTS5 over title, body and tags (untainted by long paths).
	var out []ulid.ULID
	seen := map[ulid.ULID]bool{}
	appendUnique := func(ids []ulid.ULID) bool {
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
			if q.Limit > 0 && len(out) >= q.Limit {
				return true
			}
		}
		return false
	}

	if match := ftsQuery(parsed.terms); match != "" {
		where := append([]string{"items_fts MATCH ?"}, baseWhere...)
		args := append([]any{match}, baseArgs...)
		ftsIDs, err := ix.runIDQuery(ctx,
			"items_fts f JOIN items i ON i.id = f.id",
			where, args,
			"bm25(items_fts, 0, 10.0, 1.0, 5.0), i.updated DESC",
			q.Limit,
		)
		if err != nil {
			return nil, err
		}
		if appendUnique(ftsIDs) {
			return out, nil
		}

		// 2. Ranked FTS5 over title + metadata (project, repo, branch, worktree,
		// breadcrumb, author, short_id) + tags + body.
		allWhere := append([]string{"items_all_fts MATCH ?"}, baseWhere...)
		allArgs := append([]any{match}, baseArgs...)
		allIDs, err := ix.runIDQuery(ctx,
			"items_all_fts f JOIN items i ON i.id = f.id",
			allWhere, allArgs,
			"bm25(items_all_fts, 0, 10.0, 6.0, 5.0, 1.0), i.updated DESC",
			0,
		)
		if err != nil {
			return nil, err
		}
		if appendUnique(allIDs) {
			return out, nil
		}
	}

	// 3. Case-insensitive substring fallback over haystack (catches mid-word
	// matches such as "auth" inside "feat/oauth-refresh" or hyphenated paths).
	subWhere := slices.Clone(baseWhere)
	subArgs := slices.Clone(baseArgs)
	for _, term := range parsed.terms {
		subWhere = append(subWhere, "i.haystack LIKE ? ESCAPE '\\'")
		subArgs = append(subArgs, "%"+escapeLike(strings.ToLower(term))+"%")
	}
	subIDs, err := ix.runIDQuery(ctx, "items i", subWhere, subArgs, "i.updated DESC, i.id DESC", 0)
	if err != nil {
		return nil, err
	}
	appendUnique(subIDs)
	return out, nil
}

func (ix *Index) runIDQuery(ctx context.Context, from string, where []string, args []any, order string, limit int) ([]ulid.ULID, error) {
	stmt := "SELECT i.id FROM " + from //nolint:gosec // only fixed fragments are joined; values are bound
	if len(where) > 0 {
		stmt += " WHERE " + strings.Join(where, " AND ") //nolint:gosec // fixed fragments, bound values
	}
	stmt += " ORDER BY " + order
	if limit > 0 {
		stmt += " LIMIT ?"
		args = append(args, limit)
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

type parsedQuery struct {
	terms   []string
	repos   []string
	branch  []string
	spaces  []string
	tags    []string
	authors []string
	states  []string
	types   []string
	flags   []string
}

func parseQuery(text string) parsedQuery {
	var p parsedQuery
	for _, raw := range strings.Fields(text) {
		if strings.HasPrefix(raw, "#") && len(raw) > 1 && hasAlphaNum(raw[1:]) {
			p.tags = append(p.tags, strings.ToLower(raw[1:]))
			continue
		}
		if k, v, ok := strings.Cut(raw, ":"); ok && v != "" {
			key := strings.ToLower(k)
			val := strings.ToLower(strings.Trim(v, `"'`))
			if val != "" && addFilter(&p, key, val) {
				continue
			}
		}
		// Keep free-text tokens that contain at least one letter or digit.
		if hasAlphaNum(raw) {
			p.terms = append(p.terms, raw)
		}
	}
	return p
}

func addFilter(p *parsedQuery, key, val string) bool {
	switch key {
	case "repo", "project", "in":
		p.repos = append(p.repos, val)
	case "branch", "b":
		p.branch = append(p.branch, val)
	case "space":
		p.spaces = append(p.spaces, val)
	case "tag":
		p.tags = append(p.tags, val)
	case "author", "by":
		p.authors = append(p.authors, val)
	case "state", "s":
		p.states = append(p.states, val)
	case "type", "t":
		p.types = append(p.types, val)
	case "is":
		if cond, _ := flagCondition(val); cond == "" {
			return false
		}
		p.flags = append(p.flags, val)
	default:
		return false
	}
	return true
}

func buildFilterSQL(q Query, p parsedQuery) ([]string, []any) {
	var (
		where []string
		args  []any
	)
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
	for _, r := range p.repos {
		like := "%" + escapeLike(r) + "%"
		where = append(where, "(LOWER(i.repo) LIKE ? ESCAPE '\\' OR LOWER(i.project) LIKE ? ESCAPE '\\')")
		args = append(args, like, like)
	}
	for _, b := range p.branch {
		where = append(where, "LOWER(i.branch) LIKE ? ESCAPE '\\'")
		args = append(args, "%"+escapeLike(b)+"%")
	}
	for _, sp := range p.spaces {
		where = append(where, "LOWER(i.spaces) LIKE ? ESCAPE '\\'")
		args = append(args, "%|"+escapeLike(sp)+"|%")
	}
	for _, tag := range p.tags {
		where = append(where, "LOWER(i.tags) LIKE ? ESCAPE '\\'")
		args = append(args, "%|"+escapeLike(tag)+"|%")
	}
	for _, au := range p.authors {
		where = append(where, "LOWER(i.author) LIKE ? ESCAPE '\\'")
		args = append(args, "%"+escapeLike(au)+"%")
	}
	for _, ty := range p.types {
		where = append(where, "LOWER(i.type) = ?")
		args = append(args, ty)
	}
	for _, st := range p.states {
		cond, stArgs := stateCondition(st)
		where = append(where, cond)
		args = append(args, stArgs...)
	}
	for _, fl := range p.flags {
		cond, flArgs := flagCondition(fl)
		if cond != "" {
			where = append(where, cond)
			args = append(args, flArgs...)
		}
	}
	return where, args
}

func stateCondition(st string) (string, []any) {
	switch st {
	case "todo":
		return "i.state IN ('captured', 'queued')", nil
	case "doing", "active":
		return "i.state IN ('moving', 'needs_you', 'going_cold')", nil
	case "open":
		return "i.state NOT IN ('done', 'dropped')", nil
	case "waiting":
		return "i.state = 'needs_you'", nil
	case "cold":
		return "i.state = 'going_cold'", nil
	default:
		return "LOWER(i.state) = ?", []any{st}
	}
}

func flagCondition(fl string) (string, []any) {
	switch fl {
	case "plan":
		return "i.is_plan = 1", nil
	case "pinned":
		return "i.pinned = 1", nil
	case "auto":
		return "i.origin = 'auto'", nil
	case "manual":
		return "i.origin = 'manual'", nil
	case "open":
		return "i.state NOT IN ('done', 'dropped')", nil
	case "done":
		return "i.state = 'done'", nil
	case "parked":
		return "i.state = 'parked'", nil
	case "task":
		return "i.type = 'task'", nil
	case "note":
		return "i.type = 'note'", nil
	default:
		return "", nil
	}
}

func hasAlphaNum(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// ftsQuery turns free-text tokens into a safe FTS5 query: each alphanumeric
// word becomes a quoted prefix term, and all must match.
func ftsQuery(tokens []string) string {
	var terms []string
	for _, tok := range tokens {
		words := strings.FieldsFunc(tok, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		for _, w := range words {
			terms = append(terms, `"`+w+`"*`)
		}
	}
	return strings.Join(terms, " ")
}
