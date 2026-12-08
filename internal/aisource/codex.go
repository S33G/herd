package aisource

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
)

// Codex reads Codex CLI's session files, one JSON object per line under
// ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl. It keeps the session's id,
// folder and branch from session_meta, token use from token_count events,
// and plans from completed Plan items or update_plan calls.
type Codex struct {
	Dir   string // ~/.codex/sessions
	Clock clock.Clock
	Marks Bookmarks
	Since time.Time
	Logf  func(string, ...any)
}

// Describe implements contract.Source.
func (c *Codex) Describe() contract.Info {
	return contract.Info{
		Name: "codex", Kind: contract.KindSource, Versions: []int{1},
		Description: "Sessions, token use and plans from Codex CLI's session files",
	}
}

// Start implements contract.Source.
func (c *Codex) Start(ctx context.Context, emit func(contract.Event)) error {
	return poll(ctx, c.Clock, c.Logf, func(ctx context.Context) error {
		var files []string
		err := filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // a folder that went away is skipped
			}
			if !d.IsDir() && strings.HasPrefix(d.Name(), "rollout-") && strings.HasSuffix(d.Name(), ".jsonl") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			return err
		}
		sort.Strings(files)
		var errs []error
		for _, f := range files {
			if ctx.Err() != nil {
				return nil
			}
			if err := c.scan(ctx, f, emit); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	})
}

type codexLine struct {
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Payload   struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		SessionID string `json:"session_id"`
		Cwd       string `json:"cwd"`
		Git       struct {
			Branch string `json:"branch"`
		} `json:"git"`
		Info *struct {
			Last *struct {
				Input  int64 `json:"input_tokens"`
				Cached int64 `json:"cached_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"last_token_usage"`
		} `json:"info"`
		Item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"payload"`
}

func (c *Codex) scan(ctx context.Context, path string, emit func(contract.Event)) error {
	key := "codex:" + path
	lines, m, err := newLines(ctx, c.Marks, key, path, c.Since)
	if err != nil || len(lines) == 0 {
		return err
	}
	s := &session{id: m.Session, cwd: m.Cwd, branch: m.Branch}
	var plans []contract.Event
	for _, raw := range lines {
		var l codexLine
		if json.Unmarshal(raw, &l) != nil {
			continue
		}
		p := l.Payload
		switch {
		case l.Type == "session_meta":
			s.id = p.ID
			if s.id == "" {
				s.id = p.SessionID
			}
			s.cwd, s.branch = p.Cwd, p.Git.Branch
		case l.Type == "event_msg" && p.Type == "token_count" && p.Info != nil && p.Info.Last != nil:
			// Cached input is left out, as for Claude Code.
			s.tokens += p.Info.Last.Input - p.Info.Last.Cached + p.Info.Last.Output
			s.note(l.Timestamp)
		case l.Type == "event_msg" && p.Type == "item_completed" && p.Item.Type == "Plan" && p.Item.Text != "":
			plans = append(plans, planEvent("codex", s.id, s.cwd, s.branch, p.Item.Text, l.Timestamp))
			s.note(l.Timestamp)
		case l.Type == "response_item" && p.Type == "function_call" && p.Name == "update_plan":
			if text, title := codexPlan(p.Arguments); text != "" {
				ev := planEvent("codex", s.id, s.cwd, s.branch, text, l.Timestamp)
				if title != "" {
					ev.Title = TitleOf(title)
				}
				plans = append(plans, ev)
				s.note(l.Timestamp)
			}
		}
	}
	m.Session, m.Cwd, m.Branch = s.id, s.cwd, s.branch
	for _, p := range plans {
		emit(p)
	}
	if s.seen {
		emit(s.event("codex"))
	}
	return saveMark(ctx, c.Marks, key, m)
}

// codexPlan turns update_plan's arguments into a checklist and a title.
func codexPlan(args string) (text, title string) {
	var a struct {
		Explanation string `json:"explanation"`
		Plan        []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	if json.Unmarshal([]byte(args), &a) != nil || len(a.Plan) == 0 {
		return "", ""
	}
	steps := make([]step, len(a.Plan))
	for i, p := range a.Plan {
		steps[i] = step{text: p.Step, done: p.Status == "completed"}
	}
	title = a.Explanation
	if title == "" {
		title = a.Plan[0].Step
	}
	return checklist(steps), title
}
