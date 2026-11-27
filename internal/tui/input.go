package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// prompt is a one-line text input: add a task, search, give a reason.
type prompt struct {
	label string
	text  []rune
	done  func(m *Model, text string) tea.Cmd
}

// key handles one key press. It reports whether the prompt is finished
// (entered or cancelled) and, if entered, the command to run.
func (p *prompt) key(m *Model, k tea.KeyPressMsg) (finished bool, cmd tea.Cmd) {
	switch k.String() {
	case "esc", "ctrl+c":
		return true, nil
	case "enter":
		text := strings.TrimSpace(string(p.text))
		if text == "" {
			return true, nil
		}
		return true, p.done(m, text)
	case "backspace", "ctrl+h":
		if len(p.text) > 0 {
			p.text = p.text[:len(p.text)-1]
		}
	case "ctrl+u":
		p.text = nil
	default:
		if k.Text != "" {
			p.text = append(p.text, []rune(k.Text)...)
		}
	}
	return false, nil
}

func (p *prompt) view() string { return p.label + ": " + string(p.text) + "▏" }
