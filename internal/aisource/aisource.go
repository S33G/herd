// Package aisource reads what AI coding tools leave on this machine and
// turns it into Source events: sessions with their token counts, and the
// plans the tools wrote. It keeps metadata and plan text only. Prompts,
// replies and tool output are read past and never kept or sent anywhere.
// Each source is checked against the tool's real files; see HERD-PLAN.md.
package aisource

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
)

// Poll is how often a source looks for new work.
const Poll = 30 * time.Second

// maxRead caps how much of a session file is read in one go.
const maxRead = 64 << 20

// Bookmarks remembers where a source got to. *state.DB is one.
type Bookmarks interface {
	Bookmark(ctx context.Context, key string) (string, error)
	SetBookmark(ctx context.Context, key, value string) error
}

// poll runs scan now and then every Poll until ctx ends. A failed scan is
// logged and tried again next time.
func poll(ctx context.Context, clk clock.Clock, logf func(string, ...any), scan func(context.Context) error) error {
	for {
		if err := scan(ctx); err != nil && ctx.Err() == nil && logf != nil {
			logf("%v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-clk.After(Poll):
		}
	}
}

// mark is where a source got to in one file, with what it learned from
// the part already read.
type mark struct {
	Off     int64  `json:"off"`
	Session string `json:"session,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	Branch  string `json:"branch,omitempty"`
}

func loadMark(ctx context.Context, b Bookmarks, key string) (mark, bool, error) {
	v, err := b.Bookmark(ctx, key)
	if err != nil || v == "" {
		return mark{}, false, err
	}
	var m mark
	return m, json.Unmarshal([]byte(v), &m) == nil, nil
}

func saveMark(ctx context.Context, b Bookmarks, key string, m mark) error {
	v, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return b.SetBookmark(ctx, key, string(v))
}

// newLines returns the complete lines written to a file since a mark,
// and where they end. A file that shrank is read again from the start.
// A file first seen with nothing since `since` is skipped to its end, so
// old history isn't counted as this week's work.
func newLines(ctx context.Context, b Bookmarks, key, path string, since time.Time) ([][]byte, mark, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, mark{}, err
	}
	m, seen, err := loadMark(ctx, b, key)
	if err != nil {
		return nil, mark{}, err
	}
	if !seen && info.ModTime().Before(since) {
		m.Off = info.Size()
		return nil, m, saveMark(ctx, b, key, m)
	}
	if info.Size() < m.Off {
		m = mark{}
	}
	if info.Size() == m.Off {
		return nil, m, nil
	}
	f, err := os.Open(path) //nolint:gosec // a session file under the tool's own folder
	if err != nil {
		return nil, mark{}, err
	}
	defer f.Close() //nolint:errcheck // read-only
	if _, err := f.Seek(m.Off, io.SeekStart); err != nil {
		return nil, mark{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRead))
	if err != nil {
		return nil, mark{}, err
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil, m, nil // half a line; wait for the rest
	}
	m.Off += int64(end + 1)
	var lines [][]byte
	sc := bufio.NewScanner(bytes.NewReader(data[:end+1]))
	sc.Buffer(make([]byte, 0, 64<<10), maxRead)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			lines = append(lines, append([]byte(nil), sc.Bytes()...))
		}
	}
	return lines, m, sc.Err()
}

// session adds up one session's work found in a scan.
type session struct {
	id, cwd, branch string
	last            time.Time
	tokens          int64
	added, removed  int
	seen            bool
}

func (s *session) note(at time.Time) {
	s.seen = true
	if at.After(s.last) {
		s.last = at
	}
}

func (s *session) event(tool string) contract.Event {
	return contract.Event{
		Kind: contract.EventSession, Time: s.last, Source: tool, Tool: tool, Session: s.id,
		Repo: RepoOf(s.cwd), Branch: s.branch, Tokens: s.tokens, Added: s.added, Removed: s.removed,
	}
}

func planEvent(tool, id, cwd, branch, text string, at time.Time) contract.Event {
	return contract.Event{
		Kind: contract.EventPlan, Time: at, Source: tool, Tool: tool, Session: id,
		Repo: RepoOf(cwd), Branch: branch, Title: TitleOf(text), Text: text,
	}
}

// RepoOf returns the nearest folder at or above dir holding a .git, or ""
// if there is none. It only looks; it runs no git command.
func RepoOf(dir string) string {
	for dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
	return ""
}

// TitleOf names a plan: its first heading, or its first line, cut to 80
// characters.
func TitleOf(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > 80 {
			return string(r[:79]) + "…"
		}
		return line
	}
	return "Plan"
}

// checklist writes plan steps as a Markdown checklist.
func checklist(steps []step) string {
	var b strings.Builder
	for _, s := range steps {
		box := "[ ]"
		if s.done {
			box = "[x]"
		}
		b.WriteString("- " + box + " " + strings.TrimSpace(s.text) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

type step struct {
	text string
	done bool
}

// DefaultDir is where a tool keeps its session data on a platform: tool is
// claude_code, codex or cursor; appData is %APPDATA% on Windows.
func DefaultDir(tool, goos, home, appData string) string {
	switch tool {
	case "claude_code":
		return filepath.Join(home, ".claude", "projects")
	case "codex":
		return filepath.Join(home, ".codex", "sessions")
	case "cursor":
		switch goos {
		case "darwin":
			return filepath.Join(home, "Library", "Application Support", "Cursor", "User", "globalStorage")
		case "windows":
			return filepath.Join(appData, "Cursor", "User", "globalStorage")
		}
		return filepath.Join(home, ".config", "Cursor", "User", "globalStorage")
	}
	return ""
}
