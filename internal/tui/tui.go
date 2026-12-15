// Package tui is Herd's terminal UI: the board with its Today strip, the
// notes inbox, loose ends and search, driven from the keyboard. It talks to
// the daemon only through the local API, so it always shows the same state
// as every other front end, and redraws when the daemon reports a change.
package tui

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/display"
	"herd/internal/recap"
)

// Options configure the TUI.
type Options struct {
	Clock clock.Clock
	Space string // start in this space; empty means All
	Home  string // user home folder for shortening paths; empty uses os.UserHomeDir
	// Exec runs a program on this machine for the clipboard and editor
	// targets, with stdin as its input; nil runs it for real.
	Exec func(argv []string, stdin string, done func(error) tea.Msg) tea.Cmd
}

type screenKind int

const (
	boardScreen screenKind = iota
	plansScreen
	notesScreen
	looseScreen
	autoScreen
	searchScreen
)

// tabs is how many screens the tab key cycles through.
const tabs = 5

// Model is the Bubble Tea model.
type Model struct {
	b    Backend
	clk  clock.Clock
	ctx  context.Context
	exec func(argv []string, stdin string, done func(error) tea.Msg) tea.Cmd
	home string

	width, height int
	screen        screenKind
	help          bool

	space  string
	spaces []string
	parked bool

	board api.Board
	items []api.Item // everything, for notes, parents and spaces
	loose []api.LooseEnd
	nudge *api.Nudge
	boxes []api.Timebox
	churn *api.Churn // nil while the module is off
	// conflicts are items edited on two machines while apart; settling
	// is the one on screen.
	conflicts []api.Conflict
	settling  *api.Conflict
	drift     []api.DriftWarning // repos on several machines; nil while off
	repos     []api.Repo         // repos discovery found; nil while it's off
	ticking   bool               // a one-second tick is on its way, for the countdown
	resume    *api.Resume
	recap     *api.Recap
	results   []api.Item
	query     string

	col, row int // board cursor: column 0-2, row within it
	sel      int // cursor on the notes, loose ends and search screens

	prompt    *prompt
	answering bool // the nudge's answer keys are live
	status    string
	events    <-chan api.Event
}

// New returns a model reading from b.
func New(b Backend, o Options) *Model {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Exec == nil {
		o.Exec = execLocal
	}
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir()
	}
	return &Model{b: b, clk: o.Clock, ctx: context.Background(), exec: o.Exec, home: o.Home, space: o.Space, width: 80, height: 24}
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
	nudge *api.Nudge
	boxes []api.Timebox
	churn *api.Churn
	confl []api.Conflict
	drift []api.DriftWarning
	repos []api.Repo
	err   error
}

type tickMsg struct{}

type recapMsg struct {
	rep api.Recap
	err error
}

type resumeMsg struct {
	res api.Resume
	err error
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
		if msg.err == nil {
			msg.nudge, msg.err = m.b.Nudge(m.ctx, space)
		}
		if msg.err == nil {
			msg.boxes, msg.err = m.b.Timeboxes(m.ctx)
		}
		if w, err := m.b.Churn(m.ctx, 0); err == nil {
			msg.churn = &w // otherwise the module is off, and there's no strip
		}
		msg.confl, _ = m.b.Conflicts(m.ctx) // an error means the mesh is off
		msg.drift, _ = m.b.Drift(m.ctx)
		msg.repos, _ = m.b.Repos(m.ctx) // an error means discovery is off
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
		m.board, m.items, m.loose, m.nudge, m.boxes, m.churn = msg.board, msg.items, msg.loose, msg.nudge, msg.boxes, msg.churn
		m.conflicts, m.drift, m.repos = msg.confl, msg.drift, msg.repos
		m.spaces = spacesOf(msg.items)
		m.clamp()
		return m, m.tick()
	case tickMsg:
		m.ticking = false
		return m, m.tick()
	case recapMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.recap = &msg.rep
		return m, nil
	case resumeMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		m.resume = &msg.res
	case mergedMsg:
		return m, m.merged(msg)
	case exportedMsg:
		if msg.err != nil {
			m.status = msg.err.Error()
			return m, nil
		}
		return m, m.exec(msg.argv, msg.stdin, func(err error) tea.Msg { return doneMsg{status: msg.ok, err: err} })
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

func flattenGroups[T any](gs []display.Group[T]) []T {
	var out []T
	for _, g := range gs {
		out = append(out, g.Items...)
	}
	return out
}

func (m *Model) repoOfID(id string) string {
	for _, it := range m.items {
		if it.ID == id {
			return it.Links["repo"]
		}
	}
	return ""
}

func (m *Model) itemRepo(it api.Item) string {
	return display.ItemRepo(it.Links["repo"], it.Parent, m.repoOfID)
}

// columns returns the board's three columns in project-grouped display order.
func (m *Model) columns() [3][]api.BoardEntry {
	repoOf := func(e api.BoardEntry) string { return e.Links["repo"] }
	return [3][]api.BoardEntry{
		flattenGroups(display.GroupByProject(m.board.Todo, repoOf)),
		flattenGroups(display.GroupByProject(m.board.Doing, repoOf)),
		flattenGroups(display.GroupByProject(m.board.Done, repoOf)),
	}
}

func (m *Model) looseOrder() []api.LooseEnd {
	return flattenGroups(display.GroupByProject(m.loose, func(le api.LooseEnd) string { return le.Repo }))
}

func (m *Model) searchOrder() []api.Item {
	return flattenGroups(display.GroupByProject(m.results, m.itemRepo))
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
	case autoScreen:
		return len(m.auto())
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
	if m.settling != nil {
		return m.settleKey(s)
	}
	if m.answering {
		if s == "esc" || s == "q" || s == "ctrl+c" {
			m.answering = false
			return nil
		}
		cmd, ok := m.answerKey(s)
		m.answering = !ok
		return cmd
	}
	if m.recap != nil && s == "g" {
		return m.loadRecap(nextGrouping[m.recap.By])
	}
	if m.help || m.resume != nil || m.recap != nil {
		if s == "q" || s == "ctrl+c" {
			return tea.Quit
		}
		m.help, m.resume, m.recap = false, nil, nil
		return nil
	}
	m.status = ""
	switch s {
	case "q", "ctrl+c":
		return tea.Quit
	case "?":
		m.help = true
	case "R":
		return m.loadRecap(recap.ByProject)
	case "S":
		m.sendKey()
	case "n":
		m.answering = m.nudge != nil
	case "m":
		if len(m.conflicts) > 0 {
			c := m.conflicts[0]
			m.settling = &c
		}
	case "1":
		m.screen = boardScreen
	case "2":
		m.screen, m.sel = plansScreen, 0
	case "3":
		m.screen, m.sel = notesScreen, 0
	case "4":
		m.screen, m.sel = looseScreen, 0
	case "5":
		m.screen, m.sel = autoScreen, 0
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
		case autoScreen:
			return m.autoKey(s)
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
	case "b", "B":
		return m.boxKey(s)
	case "r":
		if e, ok := m.selected(); ok {
			return func() tea.Msg {
				res, err := m.b.Resume(m.ctx, e.ShortID)
				return resumeMsg{res, err}
			}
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
	loose := m.looseOrder()
	if m.sel >= len(loose) {
		return nil
	}
	le := loose[m.sel]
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
// nextGrouping is the order g steps through the recap's groupings.
var nextGrouping = map[recap.By]recap.By{recap.ByProject: recap.ByDay, recap.ByDay: recap.ByTool, recap.ByTool: recap.ByProject}

func (m *Model) loadRecap(by recap.By) tea.Cmd {
	space := m.space
	return func() tea.Msg {
		rep, err := m.b.Recap(m.ctx, api.RecapOptions{Space: space, By: string(by)})
		return recapMsg{rep, err}
	}
}

// auto returns the auto-recorded items not yet kept or dismissed, newest
// first within each project group.
func (m *Model) auto() []api.Item {
	var out []api.Item
	for _, it := range m.items {
		if it.Origin == "auto" && (m.space == "" || hasSpace(it, m.space)) {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b api.Item) int { return strings.Compare(b.ID, a.ID) })
	return flattenGroups(display.GroupByProject(out, func(it api.Item) string { return it.Links["repo"] }))
}

func (m *Model) autoKey(s string) tea.Cmd {
	m.listKey(s)
	m.clamp()
	items := m.auto()
	if m.sel >= len(items) {
		return nil
	}
	it := items[m.sel]
	switch s {
	case "enter":
		return m.do("Kept "+it.Title, func() error {
			_, err := m.b.Keep(m.ctx, it.ShortID)
			return err
		})
	case "x":
		return m.do("Dismissed "+it.Title+"; Herd won't record it again", func() error { return m.b.DismissAuto(m.ctx, it.ShortID) })
	case "e":
		m.ask("Rename "+it.Title, func(m *Model, title string) tea.Cmd {
			return m.do("Renamed", func() error {
				_, err := m.b.Edit(m.ctx, it.ShortID, api.EditRequest{Title: &title})
				return err
			})
		})
	}
	return nil
}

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

// answerKeys maps a key to a nudge answer and how it is shown.
var answerKeys = []struct{ key, answer, label string }{
	{"k", "keep", "k keep"},
	{"p", "park", "p park"},
	{"d", "drop", "d drop"},
	{"s", "snooze", "s snooze a day"},
	{"w", "snooze", "w snooze a week"},
	{"l", "later", "l later"},
}

// answerHints lists the keys that answer the current nudge.
func (m *Model) answerHints() string {
	var out []string
	for _, a := range answerKeys {
		if m.nudge != nil && slices.Contains(m.nudge.Answers, a.answer) {
			out = append(out, a.label)
		}
	}
	return strings.Join(append(out, "esc cancel"), " · ")
}

// answerKey answers the nudge with the key pressed, if the nudge takes
// it, and reports whether it did. Other keys are ignored.
func (m *Model) answerKey(s string) (tea.Cmd, bool) {
	n := m.nudge
	if n == nil {
		return nil, true
	}
	for _, a := range answerKeys {
		if a.key != s || !slices.Contains(n.Answers, a.answer) {
			continue
		}
		req := api.AnswerRequest{Answer: a.answer}
		switch s {
		case "s":
			req.Until = m.clk.Now().Add(24 * time.Hour)
		case "w":
			req.Until = m.clk.Now().Add(7 * 24 * time.Hour)
		case "d":
			m.ask("Why let "+n.Item.Title+" go?", func(m *Model, why string) tea.Cmd {
				req.Reason = why
				return m.answer(n, req)
			})
			return nil, true
		}
		return m.answer(n, req), true
	}
	return nil, false
}

func (m *Model) answer(n *api.Nudge, req api.AnswerRequest) tea.Cmd {
	return m.do("Answered: "+req.Answer, func() error {
		_, err := m.b.AnswerNudge(m.ctx, n.Item.ShortID, req)
		return err
	})
}

// running is the time box whose clock is going, if any.
func (m *Model) running() (api.Timebox, bool) {
	for _, b := range m.boxes {
		if b.Running {
			return b, true
		}
	}
	return api.Timebox{}, false
}

// tick asks for a redraw in a second while a box counts down.
func (m *Model) tick() tea.Cmd {
	if _, ok := m.running(); !ok || m.ticking {
		return nil
	}
	m.ticking = true
	after := m.clk.After(time.Second)
	return func() tea.Msg {
		<-after
		return tickMsg{}
	}
}

// boxKey starts a box on the selected task, or pauses or resumes the one
// that is running.
func (m *Model) boxKey(s string) tea.Cmd {
	if s == "B" {
		for _, b := range m.boxes {
			action := map[bool]string{true: "pause", false: "resume"}[b.Running]
			return m.do("Time box: "+action, func() error {
				_, err := m.b.Timebox(m.ctx, b.Item.ShortID, api.TimeboxRequest{Action: action})
				return err
			})
		}
		return nil
	}
	e, ok := m.selected()
	if !ok {
		return nil
	}
	m.ask("Time box for "+e.Title+" (such as 25m)", func(m *Model, length string) tea.Cmd {
		return m.do("Time box started", func() error {
			_, err := m.b.Timebox(m.ctx, e.ShortID, api.TimeboxRequest{Action: "start", For: length})
			return err
		})
	})
	return nil
}
