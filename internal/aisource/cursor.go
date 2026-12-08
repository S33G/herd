package aisource

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"herd/internal/clock"
	"herd/internal/contract"
)

// Cursor reads Cursor's chats from its state.vscdb SQLite file, opened
// read-only. From composerHeaders it keeps each chat's last update, repo,
// branch and lines added and removed; from the chat's composerData, its
// name and to-do list, which is its plan. Cursor keeps no token spend on
// disk, so this source reports none.
type Cursor struct {
	Dir   string // the folder holding state.vscdb
	Clock clock.Clock
	Marks Bookmarks
	Since time.Time
	Logf  func(string, ...any)
}

// Describe implements contract.Source.
func (c *Cursor) Describe() contract.Info {
	return contract.Info{
		Name: "cursor", Kind: contract.KindSource, Versions: []int{1},
		Description: "Chats, lines changed and plans from Cursor's local database",
	}
}

// Start implements contract.Source.
func (c *Cursor) Start(ctx context.Context, emit func(contract.Event)) error {
	return poll(ctx, c.Clock, c.Logf, func(ctx context.Context) error { return c.scan(ctx, emit) })
}

// cursorMark is what Herd last saw of a chat.
type cursorMark struct {
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Plan    string `json:"plan,omitempty"` // checksum of the last plan sent
}

func (c *Cursor) scan(ctx context.Context, emit func(contract.Event)) error {
	path := filepath.Join(c.Dir, "state.vscdb")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close() //nolint:errcheck // read-only

	since := c.Since.UnixMilli()
	if v, _ := c.Marks.Bookmark(ctx, "cursor:since"); v != "" {
		since, _ = strconv.ParseInt(v, 10, 64)
	}
	rows, err := db.QueryContext(ctx,
		`SELECT composerId, lastUpdatedAt, value FROM composerHeaders
		 WHERE lastUpdatedAt > ? AND COALESCE(isSubagent, 0) = 0 ORDER BY lastUpdatedAt`, since)
	if err != nil {
		return err
	}
	type chat struct {
		id     string
		at     int64
		header string
	}
	var chats []chat
	for rows.Next() {
		var ch chat
		if err := rows.Scan(&ch.id, &ch.at, &ch.header); err != nil {
			_ = rows.Close()
			return err
		}
		chats = append(chats, ch)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, ch := range chats {
		if err := c.chat(ctx, db, ch.id, ch.at, ch.header, emit); err != nil {
			return err
		}
		since = max(since, ch.at)
	}
	return c.Marks.SetBookmark(ctx, "cursor:since", strconv.FormatInt(since, 10))
}

type cursorHeader struct {
	Added   int `json:"totalLinesAdded"`
	Removed int `json:"totalLinesRemoved"`
	Repos   []struct {
		Path     string `json:"repoPath"`
		Branches []struct {
			Name string `json:"branchName"`
			At   int64  `json:"lastInteractionAt"`
		} `json:"branches"`
	} `json:"trackedGitRepos"`
}

func (c *Cursor) chat(ctx context.Context, db *sql.DB, id string, atMs int64, header string, emit func(contract.Event)) error {
	var h cursorHeader
	_ = json.Unmarshal([]byte(header), &h)
	var repo, branch string
	var newest int64
	for _, r := range h.Repos {
		for _, b := range r.Branches {
			if repo == "" || b.At > newest {
				repo, branch, newest = r.Path, b.Name, b.At
			}
		}
		if repo == "" {
			repo = r.Path
		}
	}
	key := "cursor:" + id
	var m cursorMark
	if v, _ := c.Marks.Bookmark(ctx, key); v != "" {
		_ = json.Unmarshal([]byte(v), &m)
	}
	at := time.UnixMilli(atMs).UTC()

	var data []byte
	err := db.QueryRowContext(ctx, `SELECT value FROM cursorDiskKV WHERE key = ?`, "composerData:"+id).Scan(&data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var d struct {
		Name  string `json:"name"`
		Todos []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	_ = json.Unmarshal(data, &d)
	if len(d.Todos) > 0 {
		steps := make([]step, len(d.Todos))
		for i, t := range d.Todos {
			steps[i] = step{text: t.Content, done: t.Status == "completed"}
		}
		text := checklist(steps)
		sum := sha256.Sum256([]byte(d.Name + "\n" + text))
		if s := hex.EncodeToString(sum[:8]); s != m.Plan {
			ev := planEvent("cursor", id, repo, branch, text, at)
			if d.Name != "" {
				ev.Title = TitleOf(d.Name)
			}
			emit(ev)
			m.Plan = s
		}
	}
	s := &session{id: id, cwd: repo, branch: branch, added: max(0, h.Added-m.Added), removed: max(0, h.Removed-m.Removed)}
	s.note(at)
	emit(s.event("cursor"))
	m.Added, m.Removed = h.Added, h.Removed
	v, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.Marks.SetBookmark(ctx, key, string(v))
}
