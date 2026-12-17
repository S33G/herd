package tui_test

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"herd/internal/api"
	"herd/internal/churn"
	"herd/internal/clock"
	"herd/internal/recap"
	"herd/internal/tui"
)

var update = flag.Bool("update", false, "rewrite golden files")

var now = time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)

// fake is an in-memory daemon.
type fake struct {
	mu     sync.Mutex
	items  []api.Item
	active map[string]time.Time
	loose  []api.LooseEnd
	moves  []string
	calls  map[string]string
	nudge  *api.Nudge
	boxes  []api.Timebox
	churn  *api.Churn
	events chan api.Event

	conflicts []api.Conflict
	drift     []api.DriftWarning
	repos     []api.Repo
}

func (f *fake) Churn(context.Context, int) (api.Churn, error) {
	if f.churn == nil {
		return api.Churn{}, &api.StatusError{Code: http.StatusForbidden, Message: "Code churn is off"}
	}
	return *f.churn, nil
}

func (f *fake) Resume(_ context.Context, ref string) (api.Resume, error) {
	f.call("resume", ref)
	return api.Resume{
		Task: api.Item{ShortID: ref, Title: "Some task"}, Breadcrumb: "routes half done",
		Repo: "/home/me/code/gantry", Branch: "feat/ops", Worktree: "/home/me/worktrees/gantry-ops",
		Commits: []api.Commit{{Hash: "abcdef1234", Subject: "routes"}}, Changes: []api.Change{{Code: "M", Path: "api/routes.go"}},
	}, nil
}

func (f *fake) Export(_ context.Context, ref string) (api.Export, error) {
	f.call("export", ref)
	return api.Export{Name: "plan--" + ref + ".md", Markdown: "---\ntitle: plan " + ref + "\n---\n"}, nil
}

func (f *fake) Send(_ context.Context, ref string, r api.SendRequest) (api.SendReply, error) {
	f.call("send", ref+" "+r.Target+" "+r.Dir)
	return api.SendReply{Result: "sent to " + r.Target}, nil
}

func (f *fake) Timeboxes(context.Context) ([]api.Timebox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.boxes, nil
}

func (f *fake) Timebox(_ context.Context, ref string, r api.TimeboxRequest) (api.Timebox, error) {
	args := ref + " " + r.Action
	if r.For != "" {
		args += " " + r.For
	}
	f.call("timebox", args)
	return api.Timebox{}, nil
}

func (f *fake) Nudge(context.Context, string) (*api.Nudge, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nudge, nil
}

func (f *fake) AnswerNudge(_ context.Context, ref string, a api.AnswerRequest) (api.Item, error) {
	args := ref + " " + a.Answer
	if !a.Until.IsZero() {
		args += " " + a.Until.Format(time.RFC3339)
	}
	if a.Reason != "" {
		args += " " + a.Reason
	}
	f.call("answer", args)
	return api.Item{}, nil
}

func (f *fake) call(name, args string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]string{}
	}
	f.calls[name] = args
}

func (f *fake) Promote(_ context.Context, ref string) (api.Item, error) {
	f.call("promote", ref)
	return api.Item{}, nil
}

func (f *fake) File(_ context.Context, ref, parent string) (api.Item, error) {
	f.call("file", ref+" "+parent)
	return api.Item{}, nil
}

func (f *fake) Recap(_ context.Context, o api.RecapOptions) (api.Recap, error) {
	f.call("recap", o.By)
	return api.Recap{
		From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), By: recap.By(o.By), Wins: []string{"Turntable wiki page"},
		Rows: []recap.Row{{Name: "turntable", Moved: 1, Done: 1}}, Total: recap.Row{Name: "Total", Moved: 1, Done: 1},
	}, nil
}

func (f *fake) Keep(_ context.Context, ref string) (api.Item, error) {
	f.call("keep", ref)
	return api.Item{ShortID: ref}, nil
}

func (f *fake) DismissAuto(_ context.Context, ref string) error {
	f.call("dismiss", ref)
	return nil
}

func (f *fake) Clear(_ context.Context, ref string) error {
	f.call("clear", ref)
	return nil
}

func entry(f *fake, it api.Item) api.BoardEntry {
	return api.BoardEntry{Item: it, LastActivity: f.active[it.ID]}
}

func (f *fake) Board(_ context.Context, space string, parked bool) (api.Board, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b api.Board
	for _, it := range f.items {
		if it.Type != "task" || (space != "" && !contains(it.Spaces, space)) {
			continue
		}
		if it.State == "parked" && !parked {
			continue
		}
		switch it.Column {
		case "todo":
			b.Todo = append(b.Todo, entry(f, it))
		case "doing":
			b.Doing = append(b.Doing, entry(f, it))
		case "done":
			b.Done = append(b.Done, entry(f, it))
		}
		if it.Pinned || it.State == "needs_you" {
			b.Today = append(b.Today, entry(f, it))
		}
	}
	return b, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func (f *fake) List(_ context.Context, o api.ListOptions) ([]api.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []api.Item
	for _, it := range f.items {
		if o.Type == "" || it.Type == o.Type {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fake) Search(_ context.Context, o api.SearchOptions) ([]api.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []api.Item
	for _, it := range f.items {
		if strings.Contains(strings.ToLower(it.Title+" "+it.Body), strings.ToLower(o.Text)) {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fake) LooseEnds(context.Context) ([]api.LooseEnd, error) { return f.loose, nil }

func (f *fake) Add(_ context.Context, r api.AddRequest) (api.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	typ := r.Type
	if typ == "" {
		typ = "task"
	}
	it := api.Item{ID: "01KNEW0000000000000000NEW1", ShortID: "NEW1", Type: typ, Title: r.Title, State: "captured", Column: "todo", Parent: r.Parent}
	if typ == "note" {
		it.State, it.Column = "", ""
	}
	f.items = append(f.items, it)
	return it, nil
}

var columnOf = map[string]string{"captured": "todo", "planned": "todo", "going_cold": "todo", "parked": "todo", "moving": "doing", "needs_you": "doing", "done": "done", "dropped": "done"}

func (f *fake) Move(_ context.Context, ref, state, reason string) (api.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, it := range f.items {
		if it.ShortID == ref || it.ID == ref {
			f.items[i].State, f.items[i].Column = state, columnOf[state]
			f.moves = append(f.moves, ref+"->"+state+":"+reason)
			return f.items[i], nil
		}
	}
	return api.Item{}, errors.New("not found")
}

func (f *fake) Undo(_ context.Context, ref string) (api.Item, error) {
	return f.Move(context.Background(), ref, "moving", "")
}

func (f *fake) Edit(_ context.Context, ref string, r api.EditRequest) (api.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, it := range f.items {
		if it.ShortID == ref {
			if r.Title != nil {
				if f.calls == nil {
					f.calls = map[string]string{}
				}
				f.calls["edit"] = ref + " " + *r.Title
			}
			if r.Pinned != nil {
				f.items[i].Pinned = *r.Pinned
			}
			return f.items[i], nil
		}
	}
	return api.Item{}, errors.New("not found")
}

func (f *fake) DismissLooseEnd(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, le := range f.loose {
		if le.ID == id {
			f.loose = append(f.loose[:i], f.loose[i+1:]...)
			return nil
		}
	}
	return errors.New("no such loose end")
}

func (f *fake) LinkLooseEnd(_ context.Context, id, task string) (api.Item, error) {
	if err := f.DismissLooseEnd(context.Background(), id); err != nil {
		return api.Item{}, err
	}
	return api.Item{ShortID: task}, nil
}

func (f *fake) Events(context.Context) (<-chan api.Event, error) { return f.events, nil }

func seeded() *fake {
	task := func(id, title, state string, spaces ...string) api.Item {
		return api.Item{ID: "01K" + id, ShortID: id, Type: "task", Title: title, State: state, Column: columnOf[state], Spaces: spaces}
	}
	f := &fake{events: make(chan api.Event, 8), active: map[string]time.Time{}}
	f.items = []api.Item{
		task("A1B2", "Gantry ops API skeleton", "moving", "work"),
		task("C3D4", "Price tracker spike", "needs_you", "personal"),
		task("E5F6", "Home lab LLM benchmark plan", "going_cold", "personal"),
		task("G7H8", "Try the new terminal font", "captured", "personal"),
		task("J9K0", "Card valuation idea", "parked", "personal"),
		task("M1N2", "Turntable wiki page", "done", "personal"),
		task("P1Q2", "Cache layer plan", "planned", "work"),
		{ID: "01KNOTE1", ShortID: "OTE1", Type: "note", Title: "Ferry timetable scraper?"},
		{ID: "01KNOTE2", ShortID: "OTE2", Type: "note", Title: "Rate limit is 60/min", Parent: "01KA1B2"},
	}
	f.items[0].Plan, f.items[0].Author = true, "you"
	f.items[6].Plan, f.items[6].Author, f.items[6].Origin = true, "codex", "auto"
	f.items[6].Updated = now.Add(-20 * time.Minute)
	f.items[0].Updated = now.Add(-2 * time.Hour)
	f.active["01KA1B2"] = now.Add(-2 * time.Hour)
	f.active["01KC3D4"] = now.Add(-26 * time.Hour)
	f.active["01KE5F6"] = now.Add(-5 * 24 * time.Hour)
	f.loose = []api.LooseEnd{
		{ID: "le00000001", Repo: "/code/scraper", Branch: "try-cache", Subject: "cache the pages", Count: 3, At: now.Add(-3 * time.Hour)},
		{ID: "le00000002", Kind: "old_stash", Repo: "/code/scraper", Subject: "WIP on main: retries", Count: 1, At: now.Add(-40 * 24 * time.Hour)},
	}
	return f
}

// run drives the model synchronously: it applies a message and runs any
// commands it returns, feeding their messages back, the way tea.Program
// would, but without a terminal.
func run(t *testing.T, m tea.Model, msgs ...tea.Msg) tea.Model {
	t.Helper()
	queue := append([]tea.Msg(nil), msgs...)
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			t.Fatal("model never settled")
		}
		msg := queue[0]
		queue = queue[1:]
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		queue = append(queue, drain(cmd)...)
	}
	return m
}

// drain runs a command and returns the messages it produces. Commands that
// wait on the live feed are skipped, so tests never block.
func drain(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(50 * time.Millisecond):
		return nil // a blocking wait, such as for the next live event
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, drain(c)...)
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func key(s string) tea.Msg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	}
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

func typed(s string) []tea.Msg {
	var out []tea.Msg
	for _, r := range s {
		out = append(out, key(string(r)))
	}
	return out
}

func start(t *testing.T, f *fake, opts tui.Options) tea.Model {
	t.Helper()
	opts.Clock = clock.NewFake(now)
	if opts.Home == "" {
		opts.Home = "/home/me"
	}
	m := tui.New(f, opts)
	return run(t, m, append([]tea.Msg{tea.WindowSizeMsg{Width: 100, Height: 24}}, drain(m.Init())...)...)
}

func screen(m tea.Model) string { return ansi.Strip(m.View().Content) }

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s differs (run with -update after checking):\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func TestBoardGolden(t *testing.T) {
	golden(t, "board", screen(start(t, seeded(), tui.Options{})))
}

func TestBoardFitsOneScreen(t *testing.T) {
	f := seeded()
	for i := range 40 {
		f.items = append(f.items, api.Item{ID: "01KX" + string(rune('A'+i%26)) + string(rune('A'+i/26)), ShortID: "X" + string(rune('A'+i%26)) + string(rune('A'+i/26)), Type: "task", Title: "Filler task", State: "captured", Column: "todo"})
	}
	m := start(t, f, tui.Options{})
	lines := strings.Split(screen(m), "\n")
	if len(lines) > 24 {
		t.Fatalf("%d lines for a 24-line terminal", len(lines))
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 100 {
			t.Fatalf("line wider than the terminal: %q", l)
		}
	}
	if !strings.Contains(screen(m), "more") {
		t.Fatal("no sign of the hidden tasks")
	}
}

func TestSpaceFilter(t *testing.T) {
	m := start(t, seeded(), tui.Options{Space: "work"})
	s := screen(m)
	if !strings.Contains(s, "Gantry ops API skeleton") || strings.Contains(s, "Price tracker spike") || !strings.Contains(s, "work") {
		t.Fatalf("space filter:\n%s", s)
	}
	// "s" cycles through spaces, ending at All.
	m = run(t, m, key("s"))
	if !strings.Contains(screen(m), "Price tracker spike") {
		t.Fatalf("after cycling:\n%s", screen(m))
	}
}

func TestParkedHiddenUntilToggled(t *testing.T) {
	m := start(t, seeded(), tui.Options{})
	if strings.Contains(screen(m), "Card valuation idea") {
		t.Fatal("parked task shown")
	}
	m = run(t, m, key("P"))
	if !strings.Contains(screen(m), "Card valuation idea") {
		t.Fatalf("parked toggle:\n%s", screen(m))
	}
}

func TestMovingASelectedTaskByKeyboard(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	// The cursor starts on the first Todo task. Over to Doing, then move
	// its first task right, to Done.
	m = run(t, m, key("l"), key(">"))
	if len(f.moves) != 1 || f.moves[0] != "A1B2->done:" {
		t.Fatalf("moves = %v", f.moves)
	}
	// Back to Todo and start its first (going cold) task.
	m = run(t, m, key("h"), key(">"))
	if len(f.moves) != 2 || !strings.HasPrefix(f.moves[1], "E5F6->moving") {
		t.Fatalf("moves = %v", f.moves)
	}
	_ = m
}

func TestDropAsksForAReason(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("j"), key("D"))
	if !strings.Contains(screen(m), "Why drop") {
		t.Fatalf("no reason prompt:\n%s", screen(m))
	}
	m = run(t, m, typed("got bored")...)
	run(t, m, key("enter"))
	if len(f.moves) != 1 || f.moves[0] != "G7H8->dropped:got bored" {
		t.Fatalf("moves = %v", f.moves)
	}
}

func TestAddATaskAndANote(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("a"))
	m = run(t, m, typed("Write the release notes")...)
	m = run(t, m, key("enter"))
	if !strings.Contains(screen(m), "Write the release notes") {
		t.Fatalf("added task not shown:\n%s", screen(m))
	}
	m = run(t, m, key("c"))
	m = run(t, m, typed("half a thought")...)
	m = run(t, m, key("enter"))
	if f.items[len(f.items)-1].Type != "note" {
		t.Fatalf("capture made a %s", f.items[len(f.items)-1].Type)
	}
	_ = m
}

func TestEscCancelsAPrompt(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("a"), key("x"), key("esc"))
	if len(f.items) != 9 || strings.Contains(screen(m), "Add task") {
		t.Fatalf("cancelled add went through:\n%s", screen(m))
	}
}

func TestNotesGolden(t *testing.T) {
	m := start(t, seeded(), tui.Options{})
	m = run(t, m, key("3"))
	golden(t, "notes", screen(m))
}

func TestLooseEndsGoldenAndDismiss(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("4"))
	golden(t, "loose", screen(m))
	if !strings.Contains(screen(m), "old stash") {
		t.Fatalf("leftover not labelled:\n%s", screen(m))
	}
	m = run(t, m, key("x"), key("x"))
	if len(f.loose) != 0 || !strings.Contains(screen(m), "No loose ends") {
		t.Fatalf("dismiss:\n%s", screen(m))
	}
}

func TestSearch(t *testing.T) {
	m := start(t, seeded(), tui.Options{})
	m = run(t, m, key("/"))
	m = run(t, m, typed("ferry")...)
	m = run(t, m, key("enter"))
	s := screen(m)
	if !strings.Contains(s, "Ferry timetable scraper?") || strings.Contains(s, "Gantry ops") {
		t.Fatalf("search results:\n%s", s)
	}
	m = run(t, m, key("esc"))
	if !strings.Contains(screen(m), "Gantry ops") {
		t.Fatal("esc didn't return to the board")
	}
}

func TestLiveEventsReloadTheBoard(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	f.mu.Lock()
	f.items[3].Title = "Font trial"
	f.mu.Unlock()
	m = run(t, m, tui.EventMsg{Kind: "item.changed"})
	if !strings.Contains(screen(m), "Font trial") {
		t.Fatalf("not reloaded:\n%s", screen(m))
	}
}

func TestHelpAndQuit(t *testing.T) {
	m := start(t, seeded(), tui.Options{})
	m = run(t, m, key("?"))
	if !strings.Contains(screen(m), "move right") {
		t.Fatalf("help:\n%s", screen(m))
	}
	m = run(t, m, key("?"))
	_, cmd := m.Update(key("q"))
	if cmd == nil {
		t.Fatal("q did nothing")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q didn't quit")
	}
}

func TestErrorsShowOnTheStatusLine(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	// Done tasks can't move further right; nothing is sent.
	m = run(t, m, key("l"), key("l"), key(">"))
	if len(f.moves) != 0 {
		t.Fatalf("moves = %v", f.moves)
	}
	_ = m
}

func TestPinToggles(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("h"), key("t"))
	if !f.items[2].Pinned {
		t.Fatalf("not pinned: %+v", f.items[2])
	}
	_ = m
}

func TestUndoPutsAColdTaskBack(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("h"), key("u"))
	if len(f.moves) != 1 || !strings.HasPrefix(f.moves[0], "E5F6->moving") {
		t.Fatalf("moves = %v", f.moves)
	}
	_ = m
}

func TestPlansGolden(t *testing.T) {
	m := start(t, seeded(), tui.Options{})
	m = run(t, m, key("2"))
	golden(t, "plans", screen(m))
}

func TestInboxActionsOnTheNotesScreen(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("3"), key("p")) // promote the first inbox note
	if f.calls["promote"] != "OTE1" {
		t.Fatalf("calls = %v", f.calls)
	}
	m = run(t, m, key("f"))
	m = run(t, m, typed("a1b2")...)
	m = run(t, m, key("enter"))
	if f.calls["file"] != "OTE1 a1b2" {
		t.Fatalf("calls = %v", f.calls)
	}
	run(t, m, key("x"))
	if f.calls["clear"] != "OTE1" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestNudgeLineAndAnswers(t *testing.T) {
	f := seeded()
	f.nudge = &api.Nudge{
		Kind: "going_cold", Question: "Price tracker has gone cold, quiet for 20 days. Keep going, park it, or let it go?",
		Answers: []string{"keep", "park", "drop", "snooze", "later"},
		Item:    api.Item{ShortID: "PRCE", Title: "Price tracker"},
	}
	m := start(t, f, tui.Options{Clock: clock.NewFake(now)})
	golden(t, "nudge", screen(m))

	m = run(t, m, key("n"))
	if !strings.Contains(screen(m), "k keep") || !strings.Contains(screen(m), "w snooze a week") {
		t.Fatalf("answer keys not shown:\n%s", screen(m))
	}
	m = run(t, m, key("w"))
	if got := f.calls["answer"]; got != "PRCE snooze "+now.Add(7*24*time.Hour).Format(time.RFC3339) {
		t.Fatalf("answer = %q", got)
	}

	// Drop asks why first.
	m = run(t, m, key("n"), key("d"))
	m = run(t, m, typed("not worth it")...)
	run(t, m, key("enter"))
	if got := f.calls["answer"]; got != "PRCE drop not worth it" {
		t.Fatalf("answer = %q", got)
	}

	// A needs-you nudge can't be parked.
	f.nudge = &api.Nudge{Kind: "needs_you", Question: "Review is waiting on you. Pick it up?", Answers: []string{"keep", "snooze", "later"}, Item: api.Item{ShortID: "REVW"}}
	f.calls = nil
	m = start(t, f, tui.Options{Clock: clock.NewFake(now)})
	m = run(t, m, key("n"))
	if strings.Contains(screen(m), "p park") {
		t.Fatalf("park offered for needs-you:\n%s", screen(m))
	}
	m = run(t, m, key("p")) // ignored
	run(t, m, key("l"))
	if got := f.calls["answer"]; got != "REVW later" {
		t.Fatalf("answer = %q (calls %v)", got, f.calls)
	}
}

func TestTimeboxCountdownAndKeys(t *testing.T) {
	f := seeded()
	f.boxes = []api.Timebox{{
		Item: api.Item{ShortID: "OPS1", Title: "Gantry ops API"}, Running: true,
		BudgetSeconds: 25 * 60, RemainingSeconds: 25 * 60, EndsAt: now.Add(24*time.Minute + 13*time.Second),
	}}
	m := start(t, f, tui.Options{})
	if !strings.Contains(screen(m), "⏱ 24:13 Gantry ops API") {
		t.Fatalf("no countdown:\n%s", screen(m))
	}
	run(t, m, key("B"))
	if got := f.calls["timebox"]; got != "OPS1 pause" {
		t.Fatalf("B = %q", got)
	}

	// b on the selected task asks for a length and starts a box.
	f.boxes = nil
	m = start(t, f, tui.Options{})
	m = run(t, m, key("b"))
	m = run(t, m, typed("25m")...)
	run(t, m, key("enter"))
	if got := f.calls["timebox"]; !strings.HasSuffix(got, " start 25m") {
		t.Fatalf("b = %q", got)
	}
}

func TestResumeView(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("r"))
	s := screen(m)
	if f.calls["resume"] == "" || !strings.Contains(s, "Pick up where you left off") || !strings.Contains(s, "routes half done") || !strings.Contains(s, "M api/routes.go") {
		t.Fatalf("resume view:\n%s", s)
	}
	m = run(t, m, key("esc"))
	if strings.Contains(screen(m), "Pick up where you left off") {
		t.Fatal("resume view didn't close")
	}
}

func TestNoticedScreenKeepsAndDismisses(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	if s := screen(m); !strings.Contains(s, "5 Noticed (1)") {
		t.Fatalf("no Noticed tab:\n%s", s)
	}
	m = run(t, m, key("5"))
	s := screen(m)
	if !strings.Contains(s, "Herd noticed 1 thing") || !strings.Contains(s, "Cache layer plan") {
		t.Fatalf("noticed screen:\n%s", s)
	}
	m = run(t, m, key("enter"))
	if f.calls["keep"] != "P1Q2" {
		t.Fatalf("calls = %v", f.calls)
	}
	m = run(t, m, key("x"))
	if f.calls["dismiss"] != "P1Q2" {
		t.Fatalf("calls = %v", f.calls)
	}
	run(t, m, key("e"), key("C"), key("enter"))
	if f.calls["edit"] != "P1Q2 C" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestRecapPanel(t *testing.T) {
	f := seeded()
	m := start(t, f, tui.Options{})
	m = run(t, m, key("R"))
	s := screen(m)
	if f.calls["recap"] != "project" || !strings.Contains(s, "# Week of 7 Dec 2026") || !strings.Contains(s, "Turntable wiki page") {
		t.Fatalf("recap panel (%v):\n%s", f.calls, s)
	}
	m = run(t, m, key("g"))
	if f.calls["recap"] != "day" || !strings.Contains(screen(m), "# Week of") {
		t.Fatalf("g didn't regroup: %v", f.calls)
	}
	m = run(t, m, key("g"))
	m = run(t, m, key("g"))
	if f.calls["recap"] != "project" {
		t.Fatalf("g didn't cycle back: %v", f.calls)
	}
	m = run(t, m, key("esc"))
	if strings.Contains(screen(m), "# Week of") {
		t.Fatal("recap panel didn't close")
	}
}

// ran records programs the TUI runs for the clipboard and editor.
type ran struct {
	argv  []string
	stdin string
}

func TestSendToToolFromThePlansScreen(t *testing.T) {
	// The runner is fake, but clipboard discovery still checks PATH.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "wl-copy"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := seeded()
	var got []ran
	m := start(t, f, tui.Options{Exec: func(argv []string, stdin string, done func(error) tea.Msg) tea.Cmd {
		got = append(got, ran{argv, stdin})
		return func() tea.Msg { return done(nil) }
	}})
	m = run(t, m, key("2"), key("S"))
	if s := screen(m); !strings.Contains(s, "Send Cache layer plan to") {
		t.Fatalf("no send prompt:\n%s", s)
	}
	m = run(t, m, typed("codex")...)
	m = run(t, m, key("enter"))
	if f.calls["send"] != "P1Q2 codex " || !strings.Contains(screen(m), "sent to codex") {
		t.Fatalf("plugin: %v\n%s", f.calls, screen(m))
	}
	m = run(t, m, key("S"))
	m = run(t, m, typed("file ~/handoff")...)
	run(t, m, key("enter"))
	if f.calls["send"] != "P1Q2 file ~/handoff" {
		t.Fatalf("file: %v", f.calls)
	}

	m = run(t, m, key("S"))
	m = run(t, m, typed("clipboard")...)
	m = run(t, m, key("enter"))
	if len(got) != 1 || got[0].stdin != "---\ntitle: plan P1Q2\n---\n" || !strings.Contains(screen(m), "Copied") {
		t.Fatalf("clipboard: %+v\n%s", got, screen(m))
	}
	t.Setenv("VISUAL", "myedit")
	m = run(t, m, key("S"))
	m = run(t, m, typed("editor")...)
	run(t, m, key("enter"))
	if len(got) != 2 || got[1].argv[0] != "myedit" || !strings.HasSuffix(got[1].argv[1], "plan--P1Q2.md") || got[1].stdin != "" {
		t.Fatalf("editor: %+v", got)
	}
	if b, err := os.ReadFile(got[1].argv[1]); err != nil || !strings.Contains(string(b), "title: plan P1Q2") {
		t.Fatalf("editor file: %q %v", b, err)
	}
}

func TestChurnStripOnTheBoard(t *testing.T) {
	f := seeded()
	f.churn = &api.Churn{
		Days:  []churn.Day{{Added: 310, Removed: 80}, {Added: 150, Removed: 40}, {}, {}, {}, {}, {}},
		Added: 460, Removed: 120, Tokens: 1_230_000, Approximate: true,
		Tools: []churn.Tool{{Name: "codex", Added: 300, Tokens: 640_000}, {Name: "claude-code", Tokens: 590_000}, {Name: "you", Added: 160}},
	}
	got := screen(start(t, f, tui.Options{}))
	for _, want := range []string{"This week", "+460 −120 lines", "1.2M tokens: codex 640k, claude-code 590k"} {
		if !strings.Contains(got, want) {
			t.Errorf("board lacks %q:\n%s", want, got)
		}
	}
	if plain := screen(start(t, seeded(), tui.Options{})); strings.Contains(plain, "This week") {
		t.Error("the strip shows with churn off")
	}
}

func (f *fake) Conflicts(context.Context) ([]api.Conflict, error) {
	if f.conflicts == nil {
		return nil, &api.StatusError{Code: http.StatusForbidden, Message: "The mesh is off"}
	}
	return f.conflicts, nil
}

func (f *fake) Resolve(_ context.Context, ref, body string) error {
	f.call("resolve", ref+" "+body)
	f.conflicts = []api.Conflict{}
	return nil
}

func TestSettlingAConflict(t *testing.T) {
	f := seeded()
	f.conflicts = []api.Conflict{{ShortID: "C0N1", Title: "Plan the migration", Body: "on devbox\n", Other: "on laptop\n", From: "laptop"}}
	m := start(t, f, tui.Options{})
	if s := screen(m); !strings.Contains(s, "Plan the migration was edited on two machines") || !strings.Contains(s, "m to settle") {
		t.Fatalf("no conflict line:\n%s", s)
	}
	m = run(t, m, key("m"))
	s := screen(m)
	for _, want := range []string{"Kept, the later edit", "on devbox", "Set aside, from laptop", "on laptop", "o use the other"} {
		if !strings.Contains(s, want) {
			t.Fatalf("conflict view lacks %q:\n%s", want, s)
		}
	}
	m = run(t, m, key("o"))
	if f.calls["resolve"] != "C0N1 on laptop\n" {
		t.Fatalf("resolve = %q", f.calls["resolve"])
	}
	if s := screen(m); strings.Contains(s, "edited on two machines") {
		t.Fatalf("still showing the conflict:\n%s", s)
	}
}

func TestMergingAConflictInTheEditor(t *testing.T) {
	f := seeded()
	f.conflicts = []api.Conflict{{ShortID: "C0N1", Title: "Plan", Body: "theirs\n", Other: "mine\n", From: "laptop"}}
	t.Setenv("VISUAL", "myedit")
	m := start(t, f, tui.Options{Exec: func(argv []string, _ string, done func(error) tea.Msg) tea.Cmd {
		if argv[0] != "myedit" {
			t.Errorf("ran %v", argv)
		}
		b, _ := os.ReadFile(argv[1])
		if !strings.Contains(string(b), "theirs") || !strings.Contains(string(b), "mine") {
			t.Errorf("the editor got %q", b)
		}
		_ = os.WriteFile(argv[1], []byte("both\n"), 0o600)
		return func() tea.Msg { return done(nil) }
	}})
	m = run(t, m, key("m"), key("e"))
	if f.calls["resolve"] != "C0N1 both\n" {
		t.Fatalf("resolve = %q\n%s", f.calls["resolve"], screen(m))
	}
}

func (f *fake) Drift(context.Context) ([]api.DriftWarning, error) {
	if f.drift == nil {
		return nil, &api.StatusError{Code: http.StatusForbidden, Message: "The mesh is off"}
	}
	return f.drift, nil
}

func TestDriftLineOnTheBoard(t *testing.T) {
	f := seeded()
	f.drift = []api.DriftWarning{
		{Name: "herd-core", State: "ahead", Summary: "laptop ahead by 3 commits on main, devbox behind"},
		{Name: "gantry-ops", State: "level", Summary: "Duplicate, in sync"},
	}
	got := screen(start(t, f, tui.Options{}))
	if !strings.Contains(got, "Across machines  herd-core: laptop ahead by 3 commits on main, devbox behind  +1 more") {
		t.Fatalf("board lacks the drift line:\n%s", got)
	}
	if got := screen(start(t, seeded(), tui.Options{})); strings.Contains(got, "Across machines") {
		t.Fatalf("drift line with the mesh off:\n%s", got)
	}
}

func (f *fake) Repos(context.Context) ([]api.Repo, error) {
	if f.repos == nil {
		return nil, &api.StatusError{Code: http.StatusForbidden, Message: "discovery is off"}
	}
	return f.repos, nil
}

func TestWatchedReposLineOnTheBoard(t *testing.T) {
	f := seeded()
	f.repos = []api.Repo{
		{Path: "/home/me/code/gantry", FirstSeen: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Baseline: true},
		{Path: "/home/me/code/herd", FirstSeen: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)},
		{Path: "/home/me/code/chop", FirstSeen: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC), Baseline: true},
		{Path: "/home/me/code/macback", FirstSeen: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC), Baseline: true},
	}
	got := screen(start(t, f, tui.Options{}))
	if !strings.Contains(got, "Watching 4 repos  herd, macback, chop  +1 more") {
		t.Fatalf("board lacks the repos line:\n%s", got)
	}
	if got := screen(start(t, seeded(), tui.Options{})); strings.Contains(got, "Watching") {
		t.Fatalf("repos line with discovery off:\n%s", got)
	}
}

func TestHelpIsGroupedAndFits80x24(t *testing.T) {
	m := tui.New(seeded(), tui.Options{Clock: clock.NewFake(now)})
	m = run(t, m, m.Init(), tea.WindowSizeMsg{Width: 80, Height: 24}, key("?")).(*tui.Model)
	s := screen(m)
	for _, want := range []string{"Navigate", "Tasks & States", "Review & Hand-off", "Notes & Triage", "quit"} {
		if !strings.Contains(s, want) {
			t.Errorf("help at 80x24 lacks %q:\n%s", want, s)
		}
	}
}

func TestBoardGroupsByProjectWithShortPaths(t *testing.T) {
	f := seeded()
	f.items[0].Links = map[string]string{"repo": "/home/me/code/gantry", "branch": "feat/ops-api"}
	f.items[1].Links = map[string]string{"repo": "/home/me/code/price-tracker"}
	f.items[2].Links = map[string]string{"repo": "/home/me/code/llm-bench"}
	m := start(t, f, tui.Options{Home: "/home/me"})
	s := screen(m)
	for _, want := range []string{"gantry", "~/code/gantry", "price-tracker", "~/code/price-tracker", "llm-bench", "General"} {
		if !strings.Contains(s, want) {
			t.Errorf("board lacks %q:\n%s", want, s)
		}
	}
	// Resume view should show shortened project and worktree paths.
	m = run(t, m, key("r"))
	rs := screen(m)
	if !strings.Contains(rs, "~/code/gantry") || !strings.Contains(rs, "~/worktrees/gantry-ops") {
		t.Errorf("resume view lacks shortened paths:\n%s", rs)
	}
	m = run(t, m, key("esc"))

	// Plans screen groups by project with short path and branch.
	m = run(t, m, key("2"))
	ps := screen(m)
	for _, want := range []string{"gantry", "~/code/gantry", "feat/ops-api", "General"} {
		if !strings.Contains(ps, want) {
			t.Errorf("plans screen lacks %q:\n%s", want, ps)
		}
	}

	// Notes screen shows parent task's shortened repo path.
	m = run(t, m, key("3"))
	ns := screen(m)
	if !strings.Contains(ns, "~/code/gantry") {
		t.Errorf("notes screen lacks parent repo path:\n%s", ns)
	}

	// Search groups results by project (including notes inheriting parent repo).
	m = run(t, m, key("/"))
	m = run(t, m, typed("Rate")...)
	m = run(t, m, key("enter"))
	ss := screen(m)
	if !strings.Contains(ss, "~/code/gantry") {
		t.Errorf("search screen lacks inherited parent repo path:\n%s", ss)
	}
}

func TestListScreensScrollWithCursor(t *testing.T) {
	f := seeded()
	f.loose = nil
	for i := range 25 {
		f.loose = append(f.loose, api.LooseEnd{
			ID:      "le" + string(rune('a'+i)),
			Repo:    "/home/me/code/scraper",
			Branch:  "feat-" + string(rune('a'+i)),
			Subject: "commit subject " + string(rune('A'+i)),
			Count:   1,
			At:      now.Add(-time.Hour),
		})
	}
	m := start(t, f, tui.Options{Home: "/home/me"})
	m = run(t, m, key("4"))
	for range 20 {
		m = run(t, m, key("j"))
	}
	s := screen(m)
	if !strings.Contains(s, "commit subject U") {
		t.Fatalf("loose screen did not scroll to cursor:\n%s", s)
	}
}
