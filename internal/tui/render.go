package tui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"herd/internal/api"
	"herd/internal/leftover"
	"herd/internal/lifecycle"
	"herd/internal/recap"
)

var (
	colours = map[lifecycle.Colour]color.Color{
		lifecycle.Green:      lipgloss.Color("2"),
		lifecycle.Amber:      lipgloss.Color("3"),
		lifecycle.Blue:       lipgloss.Color("4"),
		lifecycle.Grey:       lipgloss.Color("8"),
		lifecycle.MutedGreen: lipgloss.Color("22"),
	}
	bold     = lipgloss.NewStyle().Bold(true)
	faint    = lipgloss.NewStyle().Faint(true)
	selected = lipgloss.NewStyle().Reverse(true)
	// nudgeStyle is calm on purpose: amber, never red.
	nudgeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
)

func glyph(state string) string {
	st := lifecycle.State(state)
	g := st.Glyph()
	if g == "" {
		return "·"
	}
	if c, ok := colours[st.Colour()]; ok {
		return lipgloss.NewStyle().Foreground(c).Render(g)
	}
	return g
}

// fit truncates s to w cells and pads it to exactly w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// age is a short, calm "how long ago".
func age(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func (m *Model) render() string {
	var lines []string
	lines = append(lines, m.header(), "")
	body := max(1, m.height-len(lines)-2) // leave the status and key lines
	var content []string
	switch {
	case m.help:
		content = helpLines()
	case m.settling != nil:
		content = conflictLines(*m.settling)
	case m.resume != nil:
		content = resumeLines(*m.resume)
	case m.recap != nil:
		content = strings.Split(strings.TrimRight(recap.Markdown(*m.recap), "\n"), "\n")
	case m.screen == plansScreen:
		content = m.plansLines(body)
	case m.screen == notesScreen:
		content = m.notesLines(body)
	case m.screen == looseScreen:
		content = m.looseLines(body)
	case m.screen == autoScreen:
		content = m.autoLines(body)
	case m.screen == searchScreen:
		content = m.searchLines(body)
	default:
		content = m.boardLines(body)
	}
	if len(content) > body {
		content = content[:body]
	}
	lines = append(lines, content...)
	for len(lines) < m.height-2 {
		lines = append(lines, "")
	}
	lines = append(lines, m.statusLine(), faint.Render(fit(m.keys(), m.width)))
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "")
	}
	return strings.Join(lines, "\n")
}

func (m *Model) header() string {
	tabs := []string{"Board", "Plans", "Notes", "Loose ends", "Noticed"}
	for i, t := range tabs {
		label := fmt.Sprintf("%d %s", i+1, t)
		if screenKind(i) == looseScreen && len(m.loose) > 0 {
			label += fmt.Sprintf(" (%d)", len(m.loose))
		}
		if n := len(m.auto()); screenKind(i) == autoScreen && n > 0 {
			label += fmt.Sprintf(" (%d)", n)
		}
		if screenKind(i) == m.screen || (i == 0 && m.screen == searchScreen) {
			tabs[i] = bold.Render(label)
		} else {
			tabs[i] = faint.Render(label)
		}
	}
	space := "All"
	if m.space != "" {
		space = m.space
	}
	right := "space: " + space
	if m.parked {
		right += " · parked shown"
	}
	if b, ok := m.running(); ok {
		right = nudgeStyle.Render("⏱ "+countdown(b.EndsAt.Sub(m.clk.Now()))+" "+b.Item.Title) + "   " + right
	}
	left := bold.Render("herd") + "   " + strings.Join(tabs, "  ")
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	return left + strings.Repeat(" ", max(1, gap)) + right
}

func (m *Model) statusLine() string {
	if m.prompt != nil {
		return m.prompt.view()
	}
	if m.status == "" && len(m.conflicts) > 0 {
		return nudgeStyle.Render("⚠ "+m.conflicts[0].Title+" was edited on two machines") + faint.Render("  m to settle")
	}
	if m.status == "" && m.nudge != nil {
		return nudgeStyle.Render("? "+m.nudge.Question) + faint.Render("  n to answer")
	}
	return m.status
}

func (m *Model) keys() string {
	switch {
	case m.prompt != nil:
		return "enter to confirm · esc to cancel"
	case m.settling != nil:
		return "k keep the later · o use the other · e merge in your editor · esc later"
	case m.answering:
		return m.answerHints()
	case m.recap != nil:
		return "g group by project, day or tool · herd recap > week.md to export · any key to close"
	case m.help, m.resume != nil:
		return "any key to close"
	case m.screen == looseScreen:
		return "j/k choose · enter link to a task · x dismiss · tab next screen · ? help · q quit"
	case m.screen == autoScreen:
		return "j/k choose · enter keep · e rename · x dismiss · tab next screen · ? help · q quit"
	case m.screen == notesScreen:
		return "j/k choose · p make a task · f file under · x clear · c capture · ? help · q quit"
	case m.screen == boardScreen:
		return "h/l/j/k choose · > < move · a add · c capture · / search · s space · ? help · q quit"
	case m.screen == plansScreen:
		return "j/k choose · S send to a tool · esc board · / search · ? help · q quit"
	default:
		return "j/k choose · esc board · / search · ? help · q quit"
	}
}

func helpLines() []string {
	rows := [][2]string{
		{"h l / ← →", "choose a column"},
		{"j k / ↓ ↑", "choose a task"},
		{"> or shift+→", "move right: start it, or mark it done"},
		{"< or shift+←", "move left: step away from it, or reopen it"},
		{"r", "pick up where you left off"},
		{"R", "the Friday recap of this week"},
		{"S", "send the plan to another tool"},
		{"b / B", "time box the task; pause or resume the box"},
		{"n", "answer the nudge: keep, park, drop, snooze or later"},
		{"m", "settle an item edited on two machines while they were apart"},
		{"!", "needs you"},
		{"z", "park it"},
		{"D", "drop it, saying why"},
		{"u", "undo going cold"},
		{"t", "pin to Today, or unpin"},
		{"a", "add a task"},
		{"c", "capture a note"},
		{"/", "search everything"},
		{"s", "next space"},
		{"P", "show or hide parked tasks"},
		{"1-5 / tab", "board, plans, notes, loose ends, what Herd noticed"},
		{"q", "quit"},
	}
	out := []string{bold.Render("Keys"), ""}
	for _, r := range rows {
		out = append(out, "  "+fit(r[0], 16)+r[1])
	}
	return out
}

// sparks draws one bar per value, scaled to the largest.
var sparks = []rune("▁▂▃▄▅▆▇█")

// churnLine is the tracking strip: lines over the week, then token spend
// with its split when that part is on. Context, not a score.
func churnLine(w api.Churn) string {
	top := 0
	for _, d := range w.Days {
		top = max(top, d.Added+d.Removed)
	}
	bars := make([]rune, len(w.Days))
	for i, d := range w.Days {
		bars[i] = ' '
		if n := d.Added + d.Removed; n > 0 {
			bars[i] = sparks[(n*(len(sparks)-1)+top-1)/top]
		}
	}
	line := bold.Render("This week") + "  " + string(bars) + "  " + fmt.Sprintf("+%d −%d lines", w.Added, w.Removed)
	if w.Tokens > 0 {
		var split []string
		for _, t := range w.Tools {
			if t.Tokens > 0 {
				split = append(split, t.Name+" "+recap.Tokens(t.Tokens))
			}
		}
		line += " · " + recap.Tokens(w.Tokens) + " tokens: " + strings.Join(split, ", ")
	}
	return line
}

func (m *Model) boardLines(height int) []string {
	now := m.clk.Now()
	var out []string
	today := make([]string, 0, len(m.board.Today))
	for _, e := range m.board.Today {
		today = append(today, glyph(e.State)+" "+e.Title)
	}
	if len(today) == 0 {
		today = append(today, faint.Render("nothing pinned or waiting on you"))
	}
	out = append(out, bold.Render("Today")+"  "+strings.Join(today, "   "))
	if m.churn != nil {
		out = append(out, churnLine(*m.churn))
	}
	if len(m.drift) > 0 {
		out = append(out, driftLine(m.drift))
	}
	if len(m.repos) > 0 {
		out = append(out, reposLine(m.repos))
	}
	out = append(out, "")

	const gap = 2
	colW := (m.width - 2*gap) / 3
	cols := m.columns()
	names := []string{"Todo", "Doing", "Done"}
	head := make([]string, 3)
	for i, n := range names {
		head[i] = fit(bold.Render(fmt.Sprintf("%s (%d)", n, len(cols[i]))), colW)
	}
	out = append(out, strings.TrimRight(strings.Join(head, strings.Repeat(" ", gap)), " "))

	rows := max(1, height-len(out))
	cells := [3][]string{}
	for c, col := range cols {
		show := col
		more := 0
		if len(col) > rows {
			// Keep the cursor in view by scrolling the column.
			start := 0
			if c == m.col && m.row >= rows-1 {
				start = m.row - (rows - 2)
			}
			show = col[start : start+rows-1]
			more = len(col) - (rows - 1)
		}
		for i, e := range show {
			idx := i
			if len(col) > rows && c == m.col && m.row >= rows-1 {
				idx += m.row - (rows - 2)
			}
			a := age(now, e.LastActivity)
			if e.Origin == "auto" {
				a = "auto " + a
			}
			text := fit(glyph(e.State)+" "+e.Title, colW-2-len(a)-1) + " " + faint.Render(a)
			if c == m.col && idx == m.row && m.screen == boardScreen && !m.help {
				text = selected.Render(ansi.Strip("›" + text))
			} else {
				text = " " + text
			}
			cells[c] = append(cells[c], fit(text, colW))
		}
		if more > 0 {
			cells[c] = append(cells[c], fit(faint.Render(fmt.Sprintf("  +%d more", more)), colW))
		}
	}
	for r := range rows {
		parts := make([]string, 3)
		empty := true
		for c := range 3 {
			if r < len(cells[c]) {
				parts[c], empty = cells[c][r], false
			} else {
				parts[c] = strings.Repeat(" ", colW)
			}
		}
		if empty {
			break
		}
		out = append(out, strings.TrimRight(strings.Join(parts, strings.Repeat(" ", gap)), " "))
	}
	return out
}

// notes returns the notes in display order: free notes, then by parent.
func (m *Model) notes() []api.Item {
	var free, nested []api.Item
	for _, it := range m.items {
		if it.Type != "note" || (m.space != "" && !hasSpace(it, m.space)) {
			continue
		}
		if it.Parent == "" {
			free = append(free, it)
		} else {
			nested = append(nested, it)
		}
	}
	return append(free, nested...)
}

func hasSpace(it api.Item, s string) bool {
	for _, x := range it.Spaces {
		if x == s {
			return true
		}
	}
	return false
}

func (m *Model) parentName(ref string) string {
	for _, it := range m.items {
		if it.ID == ref {
			return glyph(it.State) + " " + it.Title
		}
	}
	return ref
}

func (m *Model) notesLines(height int) []string {
	notes := m.notes()
	if len(notes) == 0 {
		return []string{faint.Render("No notes yet. Press c to capture one.")}
	}
	var out []string
	parent := "\x00"
	for i, n := range notes {
		if n.Parent != parent {
			if len(out) > 0 {
				out = append(out, "")
			}
			if n.Parent == "" {
				out = append(out, bold.Render("Inbox"))
			} else {
				out = append(out, bold.Render(m.parentName(n.Parent)))
			}
			parent = n.Parent
		}
		out = append(out, m.listRow(i, "  "+n.Title))
	}
	return window(out, height)
}

func (m *Model) listRow(i int, text string) string {
	if i == m.sel && !m.help {
		return selected.Render(fit("›"+ansi.Strip(text), m.width))
	}
	return " " + text
}

func window(lines []string, height int) []string {
	if len(lines) <= height {
		return lines
	}
	return lines[:height]
}

func (m *Model) looseLines(height int) []string {
	if len(m.loose) == 0 {
		return []string{faint.Render("No loose ends. Work Herd can't link to a task shows up here.")}
	}
	now := m.clk.Now()
	out := []string{bold.Render("Work not linked to a task, and work left lying around"), ""}
	for i, le := range m.loose {
		events := looseWhat(le)
		text := fmt.Sprintf("%s  %s  %s  %s", fit(le.Repo, 24), fit(le.Branch, 18), fit(le.Subject, 28), faint.Render(events+", "+age(now, le.At)))
		out = append(out, m.listRow(i, text))
	}
	return window(out, height)
}

func (m *Model) autoLines(height int) []string {
	items := m.auto()
	if len(items) == 0 {
		return []string{faint.Render("Nothing new. Work you didn't write down shows up here when auto-recording is on.")}
	}
	summary := "Herd noticed 1 thing"
	if len(items) > 1 {
		summary = fmt.Sprintf("Herd noticed %d things", len(items))
	}
	out := []string{bold.Render(summary), ""}
	for i, it := range items {
		where := it.Links["repo"]
		if b := it.Links["branch"]; b != "" {
			where += " " + b
		}
		text := fmt.Sprintf("%s %s  %s", glyph(it.State), fit(it.Title, 36), faint.Render(where))
		out = append(out, m.listRow(i, text))
	}
	return window(out, height)
}

func (m *Model) searchLines(height int) []string {
	out := []string{bold.Render(fmt.Sprintf("Search: %s", m.query)) + faint.Render(fmt.Sprintf("  %d found", len(m.results))), ""}
	for i, it := range m.results {
		mark := glyph(it.State)
		if it.Type == "note" {
			mark = faint.Render("✎")
		}
		out = append(out, m.listRow(i, mark+" "+it.Title+"  "+faint.Render(it.ShortID)))
	}
	return window(out, height)
}

// plans returns open tasks with a written plan, newest first.
func (m *Model) plans() []api.Item {
	var out []api.Item
	for _, it := range m.items {
		if it.Type != "task" || !it.Plan || it.Column == "done" || (m.space != "" && !hasSpace(it, m.space)) {
			continue
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b api.Item) int { return b.Updated.Compare(a.Updated) })
	return out
}

func (m *Model) plansLines(height int) []string {
	plans := m.plans()
	if len(plans) == 0 {
		return []string{faint.Render("No plans yet. A task with a \"## Plan\" section, or a plan from another tool, shows up here.")}
	}
	now := m.clk.Now()
	out := []string{bold.Render("Plans"), ""}
	for i, p := range plans {
		by := p.Author
		if by == "" {
			by = "you"
		}
		text := fit(glyph(p.State)+" "+p.Title, 48) + "  " + faint.Render(fit("by "+by, 14)+age(now, p.Updated))
		out = append(out, m.listRow(i, text))
	}
	return window(out, height)
}

// looseWhat says what a loose end is: a count of unlinked events, or the
// kind of leftover.
func looseWhat(le api.LooseEnd) string {
	if label, ok := leftover.Label(le.Kind); ok {
		return label
	}
	if le.Count == 1 {
		return "1 event"
	}
	return fmt.Sprintf("%d events", le.Count)
}

// countdown writes the time left as m:ss, or "time's up".
func countdown(d time.Duration) string {
	if d <= 0 {
		return "time's up"
	}
	secs := int(d.Round(time.Second) / time.Second)
	if secs >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", secs/3600, secs/60%60, secs%60)
	}
	return fmt.Sprintf("%d:%02d", secs/60, secs%60)
}

func resumeLines(r api.Resume) []string {
	out := []string{bold.Render("Pick up where you left off: " + r.Task.Title), ""}
	if r.Breadcrumb != "" {
		out = append(out, "Where you got to  "+r.Breadcrumb)
	}
	if r.Branch != "" {
		line := "Branch            " + r.Branch
		if r.Worktree != "" {
			line += faint.Render("  in " + r.Worktree)
		}
		out = append(out, line)
	}
	if len(r.Commits) > 0 {
		out = append(out, "", bold.Render("Last commits"))
		for _, c := range r.Commits {
			out = append(out, faint.Render(fmt.Sprintf("%.7s", c.Hash))+" "+c.Subject)
		}
	}
	if len(r.Changes) > 0 {
		out = append(out, "", bold.Render("Uncommitted"))
		for _, c := range r.Changes {
			out = append(out, c.Code+" "+c.Path)
		}
	}
	if r.LastNote != nil {
		out = append(out, "", "Last note  "+r.LastNote.Title)
	}
	if r.RepoError != "" {
		out = append(out, "", faint.Render("Couldn't read the repo: "+r.RepoError))
	}
	return out
}

// conflictLines shows both versions of a body edited on two machines.
func conflictLines(c api.Conflict) []string {
	out := []string{bold.Render(c.Title) + faint.Render("  edited on two machines while they were apart"), ""}
	out = append(out, bold.Render("Kept, the later edit:"))
	for _, l := range strings.Split(strings.TrimRight(c.Body, "\n"), "\n") {
		out = append(out, "  "+l)
	}
	out = append(out, "", bold.Render("Set aside, from "+c.From+":"))
	for _, l := range strings.Split(strings.TrimRight(c.Other, "\n"), "\n") {
		out = append(out, "  "+l)
	}
	return out
}

// reposLine says how many repos Herd watches and names the three found most
// recently, so the board shows discovery is working.
func reposLine(rs []api.Repo) string {
	sorted := slices.Clone(rs)
	slices.SortFunc(sorted, func(a, b api.Repo) int {
		if c := b.FirstSeen.Compare(a.FirstSeen); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	var names []string
	for _, r := range sorted[:min(3, len(sorted))] {
		names = append(names, filepath.Base(r.Path))
	}
	noun := "repos"
	if len(rs) == 1 {
		noun = "repo"
	}
	line := bold.Render(fmt.Sprintf("Watching %d %s", len(rs), noun)) + "  " + strings.Join(names, ", ")
	if len(rs) > 3 {
		line += faint.Render(fmt.Sprintf("  +%d more", len(rs)-3))
	}
	return line
}

// driftLine names the first repo found on several machines, drifted ones
// first.
func driftLine(ws []api.DriftWarning) string {
	first := ws[0]
	for _, w := range ws {
		if w.State != "level" {
			first = w
			break
		}
	}
	line := bold.Render("Across machines") + "  " + nudgeStyle.Render(first.Name+": "+first.Summary)
	if len(ws) > 1 {
		line += faint.Render(fmt.Sprintf("  +%d more", len(ws)-1))
	}
	return line
}
