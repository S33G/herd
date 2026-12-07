package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"herd/internal/api"
	"herd/internal/handoff"
)

// exportedMsg carries a program to run once a plan has been exported.
type exportedMsg struct {
	argv  []string
	stdin string
	ok    string
	err   error
}

// execLocal runs the clipboard tool in the background, or hands the
// terminal to the editor until it exits.
func execLocal(argv []string, stdin string, done func(error) tea.Msg) tea.Cmd {
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the person's clipboard tool or $EDITOR
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
		return func() tea.Msg { return done(cmd.Run()) }
	}
	return tea.ExecProcess(cmd, done)
}

// sendKey asks where to send the plan under the cursor.
func (m *Model) sendKey() {
	var ref, title string
	switch m.screen {
	case plansScreen:
		if plans := m.plans(); m.sel < len(plans) {
			ref, title = plans[m.sel].ShortID, plans[m.sel].Title
		}
	case boardScreen:
		if e, ok := m.selected(); ok {
			ref, title = e.ShortID, e.Title
		}
	}
	if ref == "" {
		return
	}
	m.ask("Send "+title+" to (clipboard, editor, file [dir] or a plugin)", func(m *Model, text string) tea.Cmd {
		target, dir, _ := strings.Cut(strings.TrimSpace(text), " ")
		switch target {
		case "clipboard":
			return m.export(ref, func(ex api.Export) ([]string, string, string, error) {
				argv, err := handoff.ClipboardCommand(runtime.GOOS, func(n string) bool { _, err := exec.LookPath(n); return err == nil })
				return argv, ex.Markdown, "Copied " + title + " to the clipboard", err
			})
		case "editor":
			return m.export(ref, func(ex api.Export) ([]string, string, string, error) {
				path, err := tempPlan(ex)
				return append(handoff.EditorCommand(os.Getenv), path), "", "Opened " + path, err
			})
		}
		return func() tea.Msg {
			where, err := m.b.Send(m.ctx, ref, api.SendRequest{Target: target, Dir: strings.TrimSpace(dir)})
			return doneMsg{status: "Sent: " + where.Result, err: err}
		}
	})
}

// export fetches the plan, then works out the program to run with it.
func (m *Model) export(ref string, then func(api.Export) ([]string, string, string, error)) tea.Cmd {
	return func() tea.Msg {
		ex, err := m.b.Export(m.ctx, ref)
		if err != nil {
			return exportedMsg{err: err}
		}
		argv, stdin, ok, err := then(ex)
		return exportedMsg{argv: argv, stdin: stdin, ok: ok, err: err}
	}
}

// tempPlan writes an exported plan to a fresh temporary file.
func tempPlan(ex api.Export) (string, error) {
	dir, err := os.MkdirTemp("", "herd-send")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, ex.Name)
	return path, os.WriteFile(path, []byte(ex.Markdown), 0o600)
}
