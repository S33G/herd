// Package tui is Herd's terminal UI: the board with its Today strip, the
// notes inbox, loose ends and search, driven from the keyboard. It talks to
// the daemon only through the local API, so it always shows the same state
// as every other front end, and redraws when the daemon reports a change.
package tui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"herd/internal/api"
	"herd/internal/clock"
)

// Options configure the TUI.
type Options struct {
	Clock clock.Clock
	Space string // start in this space; empty means All
}

type screenKind int

const (
	boardScreen screenKind = iota
	plansScreen
	notesScreen
	looseScreen
	searchScreen
)

// tabs is how many screens the tab key cycles through.
const tabs = 4

// Model is the Bubble Tea model.
type Model struct {
	b   Backend
	clk clock.Clock
	ctx context.Context

	width, height int
	screen        screenKind
	help          bool

	space  string
	spaces []string
	parked bool

	board   api.Board
	items   []api.Item // everything, for notes, parents and spaces
	loose   []api.LooseEnd
	results []api.Item
	query   string

	col, row int // board cursor: column 0-2, row within it
	sel      int // cursor on the notes, loose ends and search screens

	prompt *prompt
	status string
	events <-chan api.Event
}

// New returns a model reading from b.
func New(b Backend, o Options) *Model {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	return &Model{b: b, clk: o.Clock, ctx: context.Background(), space: o.Space, width: 80, height: 24}
}

// Run starts the TUI on the terminal and returns when the person quits.
func Run(ctx context.Context, b Backend, o Options) error {
	m := New(b, o)
	m.ctx = ctx
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return err
}

// EventMsg is a change reported by the daemon's live feed.
type EventMsg api.Event

type loadedMsg struct {
	board api.Board
	items []api.Item
	loose []api.LooseEnd
	err   error
}

type subscribedMsg struct{ ch <-chan api.Event }

type doneMsg struct {
	status string
	err    error
}

type searchMsg struct {
	items []api.Item
	err   error
}

// Init loads the board and subscribes to the live feed.
func (m *Model) Init() tea.Cmd { return tea.Batch(m.load(), m.subscribe()) }

func (m *Model) load() tea.Cmd {
	space, parked := m.space, m.parked
	return func() tea.Msg {
		var msg loadedMsg
		msg.board, msg.err = m.b.Board(m.ctx, space, parked)
		if msg.err == nil {
			msg.items, msg.err = m.b.List(m.ctx, api.ListOptions{})
		}
		if msg.err == nil {
			msg.loose, msg.err = m.b.LooseEnds(m.ctx)
		}
		return msg
	}
}

func (m *Model) subscribe() tea.Cmd {
	return func() tea.Msg {
		ch, err := m.b.Events(m.ctx)
		if err != nil {
			return doneMsg{err: err}
		}
		return subscribedMsg{ch}
	}
}

func wait(ch <-chan api.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return EventMsg(ev)
	}
}

// Update handles one message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loadedMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.board, m.items, m.loose = msg.board, msg.items, msg.loose
		m.spaces = spacesOf(msg.items)
		m.clamp()
	case subscribedMsg:
		m.events = msg.ch
		return m, wait(msg.ch)
	case EventMsg:
		cmds := []tea.Cmd{m.load()}
		if m.events != nil {
			cmds = append(cmds, wait(m.events))
		}
		return m, tea.Batch(cmds...)
	case doneMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
		} else {
			m.status = msg.status
		}
		return m, m.load()
	case searchMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.results, m.sel, m.screen = msg.items, 0, searchScreen
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func spacesOf(items []api.Item) []string {
	var out []string
	for _, it := range items {
		for _, s := range it.Spaces {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return out
}

// columns returns the board's three columns.
func (m *Model) columns() [3][]api.BoardEntry {
	return [3][]api.BoardEntry{m.board.Todo, m.board.Doing, m.board.Done}
}

func (m *Model) clamp() {
	m.col = max(0, min(m.col, 2))
	n := len(m.columns()[m.col])
	m.row = max(0, min(m.row, n-1))
	m.sel = max(0, min(m.sel, m.listLen()-1))
}

func (m *Model) listLen() int {
	switch m.screen {
	case plansScreen:
		return len(m.plans())
	case notesScreen:
		return len(m.notes())
	case looseScreen:
		return len(m.loose)
	case searchScreen:
		return len(m.results)
	}
	return 0
}

// selected returns the task under the board cursor.
func (m *Model) selected() (api.BoardEntry, bool) {
	col := m.columns()[m.col]
	if m.row < 0 || m.row >= len(col) {
		return api.BoardEntry{}, false
	}
	return col[m.row], true
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	if m.prompt != nil {
		finished, cmd := m.prompt.key(m, k)
		if finished {
			m.prompt = nil
		}
		return cmd
	}
	s := k.String()
	if m.help {
		if s == "q" || s == "ctrl+c" {
			return tea.Quit
		}
		m.help = false
		return nil
	}
	m.status = ""
	switch s {
	case "q", "ctrl+c":
		return tea.Quit
	case "?":
		m.help = true
	case "1":
		m.screen = boardScreen
	case "2":
		m.screen, m.sel = plansScreen, 0
	case "3":
		m.screen, m.sel = notesScreen, 0
	case "4":
		m.screen, m.sel = looseScreen, 0
	case "tab":
		m.screen, m.sel = (m.screen+1)%tabs, 0
	case "esc":
		m.screen = boardScreen
	case "s":
		m.space = nextSpace(m.space, m.spaces)
		return m.load()
	case "P":
		m.parked = !m.parked
		return m.load()
	case "a":
		m.ask("Add task", func(m *Model, text string) tea.Cmd {
			return m.do("Added "+text, func() error {
				_, err := m.b.Add(m.ctx, api.AddRequest{Title: text, Spaces: m.spaceList()})
				return err
			})
		})
	case "c":
		m.ask("Capture a note", func(m *Model, text string) tea.Cmd {
			return m.do("Captured", func() error {
				_, err := m.b.Add(m.ctx, api.AddRequest{Type: "note", Title: text, Spaces: m.spaceList()})
				return err
			})
		})
	case "/":
		m.ask("Search", func(m *Model, text string) tea.Cmd {
			m.query = text
			space := m.space
			return func() tea.Msg {
				items, err := m.b.Search(m.ctx, api.SearchOptions{Text: text, Space: space})
				return searchMsg{items, err}
			}
		})
	default:
		switch m.screen {
		case boardScreen:
			return m.boardKey(s)
		case looseScreen:
			return m.looseKey(s)
		case notesScreen:
			return m.notesKey(s)
		default:
			m.listKey(s)
		}
	}
	m.clamp()
	return nil
}

func (m *Model) spaceList() []string {
	if m.space == "" {
		return nil
	}
	return []string{m.space}
}

func nextSpace(cur string, spaces []string) string {
	all := append([]string{""}, spaces...)
	i := slices.Index(all, cur)
	return all[(i+1)%len(all)]
}

func (m *Model) ask(label string, done func(*Model, string) tea.Cmd) {
	m.prompt = &prompt{label: label, done: done}
}

// do runs an action against the daemon, then reloads.
func (m *Model) do(ok string, f func() error) tea.Cmd {
	return func() tea.Msg {
		if err := f(); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{status: ok}
	}
}

func (m *Model) listKey(s string) {
	switch s {
	case "j", "down":
		m.sel++
	case "k", "up":
		m.sel--
	}
}

func (m *Model) boardKey(s string) tea.Cmd {
	switch s {
	case "h", "left":
		m.col--
		m.row = 0
	case "l", "right":
		m.col++
		m.row = 0
	case "j", "down":
		m.row++
	case "k", "up":
		m.row--
	case ">", "shift+right":
		return m.shift(+1)
	case "<", "shift+left":
		return m.shift(-1)
	case "!":
		return m.moveTo("needs_you", "")
	case "z":
		return m.moveTo("parked", "")
	case "u":
		if e, ok := m.selected(); ok {
			return m.do("Back in Doing: "+e.Title, func() error {
				_, err := m.b.Undo(m.ctx, e.ShortID)
				return err
			})
		}
	case "t":
		if e, ok := m.selected(); ok {
			pin := !e.Pinned
			return m.do(map[bool]string{true: "Pinned", false: "Unpinned"}[pin], func() error {
				_, err := m.b.Edit(m.ctx, e.ShortID, api.EditRequest{Pinned: &pin})
				return err
			})
		}
	case "D":
		if e, ok := m.selected(); ok {
			m.ask("Why drop "+e.Title, func(m *Model, reason string) tea.Cmd {
				return m.do("Dropped "+e.Title, func() error {
					_, err := m.b.Move(m.ctx, e.ShortID, "dropped", reason)
					return err
				})
			})
		}
	}
	m.clamp()
	return nil
}

// shift moves the selected task one column right or left, the keyboard
// version of dragging it.
func (m *Model) shift(dir int) tea.Cmd {
	e, ok := m.selected()
	if !ok {
		return nil
	}
	to := ""
	switch {
	case dir > 0 && e.Column == "todo":
		to = "moving"
	case dir > 0 && e.Column == "doing":
		to = "done"
	case dir < 0 && e.Column == "doing":
		to = "going_cold"
	case dir < 0 && e.Column == "done":
		to = "captured"
	}
	if to == "" {
		return nil
	}
	return m.moveTo(to, "")
}

func (m *Model) moveTo(state, reason string) tea.Cmd {
	e, ok := m.selected()
	if !ok {
		return nil
	}
	return m.do(e.Title+" → "+strings.ReplaceAll(state, "_", " "), func() error {
		_, err := m.b.Move(m.ctx, e.ShortID, state, reason)
		return err
	})
}

func (m *Model) looseKey(s string) tea.Cmd {
	m.listKey(s)
	m.clamp()
	if m.sel >= len(m.loose) {
		return nil
	}
	le := m.loose[m.sel]
	switch s {
	case "x":
		return m.do("Dismissed", func() error { return m.b.DismissLooseEnd(m.ctx, le.ID) })
	case "enter":
		m.ask("Link "+le.Branch+" to task", func(m *Model, ref string) tea.Cmd {
			return m.do("Linked", func() error {
				_, err := m.b.LinkLooseEnd(m.ctx, le.ID, ref)
				return err
			})
		})
	}
	return nil
}

// View draws the current screen.
func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "herd"
	return v
}

// notesKey handles the inbox actions: promote, file and clear.
func (m *Model) notesKey(s string) tea.Cmd {
	m.listKey(s)
	m.clamp()
	notes := m.notes()
	if m.sel >= len(notes) {
		return nil
	}
	n := notes[m.sel]
	switch s {
	case "p":
		return m.do("Now a task: "+n.Title, func() error {
			_, err := m.b.Promote(m.ctx, n.ShortID)
			return err
		})
	case "f":
		m.ask("File "+n.Title+" under (task, folder or file)", func(m *Model, parent string) tea.Cmd {
			return m.do("Filed", func() error {
				_, err := m.b.File(m.ctx, n.ShortID, parent)
				return err
			})
		})
	case "x":
		return m.do("Cleared "+n.Title, func() error { return m.b.Clear(m.ctx, n.ShortID) })
	}
	return nil
}
