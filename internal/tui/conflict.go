package tui

import (
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"herd/internal/api"
	"herd/internal/handoff"
)

// mergedMsg says the editor closed on a merge file.
type mergedMsg struct {
	ref, path string
	err       error
}

// settleKey answers the conflict on screen.
func (m *Model) settleKey(s string) tea.Cmd {
	c := *m.settling
	switch s {
	case "k":
		m.settling = nil
		return m.resolve(c.ShortID, c.Body)
	case "o":
		m.settling = nil
		return m.resolve(c.ShortID, c.Other)
	case "e":
		m.settling = nil
		path, err := mergeFile(c)
		if err != nil {
			m.status = err.Error()
			return nil
		}
		argv := append(handoff.EditorCommand(os.Getenv), path)
		return m.exec(argv, "", func(err error) tea.Msg { return mergedMsg{ref: c.ShortID, path: path, err: err} })
	case "q", "ctrl+c":
		return tea.Quit
	case "esc":
		m.settling = nil
	}
	return nil
}

func (m *Model) resolve(ref, body string) tea.Cmd {
	m.conflicts = nil // the reload brings back any still waiting
	return m.do("Settled. Your other machines take it on their next sync.", func() error {
		return m.b.Resolve(m.ctx, ref, body)
	})
}

// merged reads what the person saved in the editor and settles with it.
func (m *Model) merged(msg mergedMsg) tea.Cmd {
	defer os.RemoveAll(filepath.Dir(msg.path)) //nolint:errcheck // a temp folder we made
	if msg.err != nil {
		m.status = "editor: " + msg.err.Error()
		return nil
	}
	body, err := os.ReadFile(msg.path)
	if err != nil {
		m.status = err.Error()
		return nil
	}
	return m.resolve(msg.ref, string(body))
}

// mergeFile writes both versions into a file for the editor.
func mergeFile(c api.Conflict) (string, error) {
	dir, err := os.MkdirTemp("", "herd-merge")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "merge-"+c.ShortID+".md")
	text := c.Body + "\n<!-- set aside, from " + c.From + ": merge what you want to keep, then save -->\n\n" + c.Other
	return path, os.WriteFile(path, []byte(text), 0o600)
}
