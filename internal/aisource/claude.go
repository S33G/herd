package aisource

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
)

// ClaudeCode reads Claude Code's session files, one JSON object per line
// under ~/.claude/projects/<project>/<session>.jsonl. From assistant lines
// it keeps the session id, folder, branch, time and token usage; from
// ExitPlanMode tool calls, the plan.
type ClaudeCode struct {
	Dir   string // ~/.claude/projects
	Clock clock.Clock
	Marks Bookmarks
	Since time.Time // history before this is skipped on first sight
	Logf  func(string, ...any)
}

// Describe implements contract.Source.
func (c *ClaudeCode) Describe() contract.Info {
	return contract.Info{
		Name: "claude-code", Kind: contract.KindSource, Versions: []int{1},
		Description: "Sessions, token use and plans from Claude Code's session files",
	}
}

// Start implements contract.Source.
func (c *ClaudeCode) Start(ctx context.Context, emit func(contract.Event)) error {
	return poll(ctx, c.Clock, c.Logf, func(ctx context.Context) error {
		files, err := filepath.Glob(filepath.Join(c.Dir, "*", "*.jsonl"))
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

// claudeLine is the little of a Claude Code line Herd reads.
type claudeLine struct {
	Type      string    `json:"type"`
	SessionID string    `json:"sessionId"`
	Timestamp time.Time `json:"timestamp"`
	Cwd       string    `json:"cwd"`
	GitBranch string    `json:"gitBranch"`
	Message   struct {
		Usage *struct {
			Input         int64 `json:"input_tokens"`
			CacheCreation int64 `json:"cache_creation_input_tokens"`
			Output        int64 `json:"output_tokens"`
		} `json:"usage"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeBlock struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Input struct {
		Plan string `json:"plan"`
	} `json:"input"`
}

func (c *ClaudeCode) scan(ctx context.Context, path string, emit func(contract.Event)) error {
	key := "claude_code:" + path
	lines, m, err := newLines(ctx, c.Marks, key, path, c.Since)
	if err != nil || len(lines) == 0 {
		return err
	}
	sessions := map[string]*session{}
	var order []string
	var plans []contract.Event
	for _, raw := range lines {
		var l claudeLine
		if json.Unmarshal(raw, &l) != nil || l.Type != "assistant" || l.SessionID == "" {
			continue
		}
		s := sessions[l.SessionID]
		if s == nil {
			s = &session{id: l.SessionID}
			sessions[l.SessionID] = s
			order = append(order, l.SessionID)
		}
		if l.Cwd != "" {
			s.cwd = l.Cwd
		}
		if l.GitBranch != "" {
			s.branch = l.GitBranch
		}
		s.note(l.Timestamp)
		if u := l.Message.Usage; u != nil {
			// Cache reads are left out: they cost a tenth as much and
			// would swamp the number.
			s.tokens += u.Input + u.CacheCreation + u.Output
		}
		var blocks []claudeBlock
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_use" && b.Name == "ExitPlanMode" && b.Input.Plan != "" {
				plans = append(plans, planEvent("claude-code", l.SessionID, s.cwd, s.branch, b.Input.Plan, l.Timestamp))
			}
		}
	}
	for _, p := range plans {
		emit(p)
	}
	for _, id := range order {
		emit(sessions[id].event("claude-code"))
	}
	return saveMark(ctx, c.Marks, key, m)
}
