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
	"herd/internal/display"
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

// projectHeader draws a compact "name  ~/short/path" heading inside w cells.
// Unlinked items get a quiet faint "General".
func projectHeader(name, rawPath, home string, w int) string {
	if rawPath == "" {
		return fit(faint.Render(name), w)
	}
	short := display.ShortPath(rawPath, home)
	if short == "" || short == name {
		return fit(bold.Render(name), w)
	}
	nw := ansi.StringWidth(name)
	avail := w - nw - 2
	if avail < 4 {
		return fit(bold.Render(name), w)
	}
	return fit(bold.Render(name)+"  "+faint.Render(display.FitPath(short, avail)), w)
}

func (m *Model) render() string {
	var lines []string
	lines = append(lines, m.header(), "")
	body := max(1, m.height-len(lines)-2) // leave the status and key lines
	var content []string
	switch {
	case m.help:
		content = helpLines(m.width)
	case m.settling != nil:
		content = conflictLines(*m.settling)
	case m.resume != nil:
		content = resumeLines(*m.resume, m.home)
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

type helpGroup struct {
	title string
	rows  [][2]string
}

func helpLines(width int) []string {
	leftGroups := []helpGroup{
		{
			title: "Navigate",
			rows: [][2]string{
				{"h l / ← →", "choose column"},
				{"j k / ↓ ↑", "choose item"},
				{"1-5 / tab", "switch screen"},
				{"/", "search everything"},
				{"s", "next space"},
				{"P", "show or hide parked"},
			},
		},
		{
			title: "Tasks & States",
			rows: [][2]string{
				{"> / shift+→", "move right (start / done)"},
				{"< / shift+←", "move left (cold / reopen)"},
				{"a", "add a task"},
				{"t", "pin or unpin Today"},
				{"!", "mark needs you"},
				{"z", "park it"},
				{"D", "drop it, saying why"},
				{"u", "undo Herd's last move"},
				{"b / B", "time box; pause or resume"},
			},
		},
	}
	rightGroups := []helpGroup{
		{
			title: "Review & Hand-off",
			rows: [][2]string{
				{"r", "pick up where you left off"},
				{"R", "Friday recap of this week"},
				{"S", "send plan to a tool"},
				{"n", "answer the nudge"},
				{"m", "settle a sync conflict"},
			},
		},
		{
			title: "Notes & Triage",
			rows: [][2]string{
				{"c", "capture a note"},
				{"p / f / x", "notes: task / file / clear"},
				{"enter / x", "loose: link / dismiss"},
				{"enter / e / x", "noticed: keep / rename / dismiss"},
				{"q", "quit"},
			},
		},
	}

	renderCol := func(gs []helpGroup, keyW, colW int) []string {
		var out []string
		for i, g := range gs {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, bold.Render(g.title))
			for _, r := range g.rows {
				line := " " + fit(r[0], keyW) + " " + r[1]
				out = append(out, fit(line, colW))
			}
		}
		return out
	}

	if width < 76 {
		all := append(leftGroups, rightGroups...)
		return renderCol(all, 14, width)
	}
	const gap = 2
	colW := (width - gap) / 2
	left := renderCol(leftGroups, 12, colW)
	right := renderCol(rightGroups, 14, width-colW-gap)
	n := max(len(left), len(right))
	out := make([]string, n)
	for i := range n {
		l := strings.Repeat(" ", colW)
		if i < len(left) {
			l = left[i]
		}
		r := ""
		if i < len(right) {
			r = right[i]
		}
		out[i] = strings.TrimRight(l+strings.Repeat(" ", gap)+r, " ")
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
		item := glyph(e.State) + " " + e.Title
		if p := display.ShortPath(e.Links["repo"], m.home); p != "" {
			item += " " + faint.Render(display.FitPath(p, 24))
		}
		today = append(today, item)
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
	out = append(out, faint.Render(strings.Repeat("─", max(1, m.width))))

	const gap = 2
	colW := (m.width - 2*gap) / 3
	rawCols := [3][]api.BoardEntry{m.board.Todo, m.board.Doing, m.board.Done}
	names := []string{"Todo", "Doing", "Done"}
	head := make([]string, 3)
	for i, n := range names {
		head[i] = fit(bold.Render(fmt.Sprintf("%s (%d)", n, len(rawCols[i]))), colW)
	}
	out = append(out, strings.TrimRight(strings.Join(head, strings.Repeat(" ", gap)), " "))

	rows := max(1, height-len(out))
	cells := [3][]string{}
	repoOf := func(e api.BoardEntry) string { return e.Links["repo"] }
	for c, col := range rawCols {
		groups := display.GroupByProject(col, repoOf)
		grouped := display.HasLinked(groups)
		var lines []string
		itemIdx := 0
		selLine, selHead := -1, -1
		for _, g := range groups {
			groupHead := -1
			if grouped {
				groupHead = len(lines)
				lines = append(lines, projectHeader(g.Name, g.Path, m.home, colW))
			}
			for _, e := range g.Items {
				a := age(now, e.LastActivity)
				if e.Origin == "auto" {
					a = strings.TrimSpace("auto " + a)
				}
				titleW := colW - 2
				if a != "" {
					titleW -= len(a) + 1
				}
				text := fit(glyph(e.State)+" "+e.Title, titleW)
				if a != "" {
					text += " " + faint.Render(a)
				}
				if c == m.col && itemIdx == m.row && m.screen == boardScreen && !m.help {
					selLine = len(lines)
					selHead = groupHead
					text = selected.Render(ansi.Strip("›" + text))
				} else {
					text = " " + text
				}
				lines = append(lines, fit(text, colW))
				itemIdx++
			}
		}
		cells[c] = scrollColumn(lines, selLine, selHead, rows, colW)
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

// scrollColumn trims a column's visual lines to rows, keeping selLine (and
// its project header selHead when adjacent) in view, and adds a "+N more"
// line when items remain hidden below.
func scrollColumn(lines []string, selLine, selHead, rows, colW int) []string {
	if len(lines) <= rows {
		return lines
	}
	if rows <= 1 {
		return []string{fit(faint.Render(fmt.Sprintf("  +%d more", len(lines))), colW)}
	}
	capRows := rows - 1
	start := 0
	if selLine >= capRows {
		start = selLine - (capRows - 1)
	}
	if selHead >= 0 && selHead < start && selLine-selHead < capRows {
		start = selHead
	}
	if start+capRows > len(lines) {
		start = max(0, len(lines)-capRows)
	}
	show := append([]string(nil), lines[start:start+capRows]...)
	more := len(lines) - (start + capRows)
	if more > 0 {
		show = append(show, fit(faint.Render(fmt.Sprintf("  +%d more", more)), colW))
	} else if start > 0 && start+capRows < len(lines) {
		show = append(show, lines[start+capRows])
	} else if len(show) < rows && start > 0 {
		show = append([]string{lines[start-1]}, show...)
	}
	return show
}

// scrollWindow returns a viewport of at most height lines keeping cursorLine
// (and its group header headerLine when it fits) visible.
func scrollWindow(lines []string, cursorLine, headerLine, height int) []string {
	if len(lines) <= height || height <= 0 {
		return lines
	}
	start := 0
	if cursorLine >= height {
		start = cursorLine - height + 1
	}
	if headerLine >= 0 && headerLine < start && cursorLine-headerLine < height {
		start = headerLine
	}
	if start+height > len(lines) {
		start = max(0, len(lines)-height)
	}
	return lines[start : start+height]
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

func (m *Model) parentHeader(ref string) string {
	for _, it := range m.items {
		if it.ID == ref {
			head := bold.Render(glyph(it.State) + " " + it.Title)
			if p := display.ShortPath(it.Links["repo"], m.home); p != "" {
				head += "  " + faint.Render(display.FitPath(p, max(12, m.width-ansi.StringWidth(it.Title)-6)))
			}
			return head
		}
	}
	return bold.Render(ref)
}

func (m *Model) notesLines(height int) []string {
	notes := m.notes()
	if len(notes) == 0 {
		return []string{faint.Render("No notes yet. Press c to capture one.")}
	}
	var out []string
	parent := "\x00"
	curLine, curHead, groupHead := 0, -1, -1
	for i, n := range notes {
		if n.Parent != parent {
			if len(out) > 0 {
				out = append(out, "")
			}
			groupHead = len(out)
			if n.Parent == "" {
				out = append(out, bold.Render("Inbox"))
			} else {
				out = append(out, m.parentHeader(n.Parent))
			}
			parent = n.Parent
		}
		row := "  " + n.Title
		if n.Parent == "" {
			if p := display.ShortPath(n.Links["repo"], m.home); p != "" {
				row += "  " + faint.Render(display.FitPath(p, 30))
			}
		}
		if i == m.sel {
			curLine, curHead = len(out), groupHead
		}
		out = append(out, m.listRow(i, row))
	}
	return scrollWindow(out, curLine, curHead, height)
}

func (m *Model) listRow(i int, text string) string {
	if i == m.sel && !m.help {
		return selected.Render(fit("›"+ansi.Strip(text), m.width))
	}
	return " " + text
}

func (m *Model) looseLines(height int) []string {
	if len(m.loose) == 0 {
		return []string{faint.Render("No loose ends. Work Herd can't link to a task shows up here.")}
	}
	now := m.clk.Now()
	out := []string{bold.Render("Work not linked to a task, and work left lying around")}
	groups := display.GroupByProject(m.loose, func(le api.LooseEnd) string { return le.Repo })
	idx := 0
	curLine, curHead := 0, -1
	for _, g := range groups {
		out = append(out, "")
		groupHead := len(out)
		out = append(out, projectHeader(g.Name, g.Path, m.home, m.width))
		for _, le := range g.Items {
			branch := le.Branch
			if branch == "" {
				branch = "—"
			}
			meta := looseWhat(le) + ", " + age(now, le.At)
			const metaW = 20
			subjW := max(16, m.width-2-18-2-metaW-4)
			text := fmt.Sprintf(" %s  %s  %s", fit(branch, 18), fit(le.Subject, subjW), faint.Render(fmt.Sprintf("%*s", metaW, meta)))
			if idx == m.sel {
				curLine, curHead = len(out), groupHead
			}
			out = append(out, m.listRow(idx, text))
			idx++
		}
	}
	return scrollWindow(out, curLine, curHead, height)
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
	out := []string{bold.Render(summary)}
	groups := display.GroupByProject(items, func(it api.Item) string { return it.Links["repo"] })
	grouped := display.HasLinked(groups)
	idx := 0
	curLine, curHead := 0, -1
	for _, g := range groups {
		groupHead := -1
		if grouped {
			out = append(out, "")
			groupHead = len(out)
			out = append(out, projectHeader(g.Name, g.Path, m.home, m.width))
		} else if len(out) == 1 {
			out = append(out, "")
		}
		for _, it := range g.Items {
			text := fmt.Sprintf(" %s %s", glyph(it.State), fit(it.Title, max(20, m.width-24)))
			if b := it.Links["branch"]; b != "" {
				text += "  " + faint.Render(b)
			}
			if idx == m.sel {
				curLine, curHead = len(out), groupHead
			}
			out = append(out, m.listRow(idx, text))
			idx++
		}
	}
	return scrollWindow(out, curLine, curHead, height)
}

func (m *Model) searchLines(height int) []string {
	out := []string{bold.Render(fmt.Sprintf("Search: %s", m.query)) + faint.Render(fmt.Sprintf("  %d found", len(m.results)))}
	if len(m.results) == 0 {
		return out
	}
	groups := display.GroupByProject(m.results, m.itemRepo)
	grouped := display.HasLinked(groups)
	idx := 0
	curLine, curHead := 0, -1
	for _, g := range groups {
		groupHead := -1
		if grouped {
			out = append(out, "")
			groupHead = len(out)
			out = append(out, projectHeader(g.Name, g.Path, m.home, m.width))
		} else if len(out) == 1 {
			out = append(out, "")
		}
		for _, it := range g.Items {
			mark := glyph(it.State)
			if it.Type == "note" {
				mark = faint.Render("✎")
			}
			if idx == m.sel {
				curLine, curHead = len(out), groupHead
			}
			out = append(out, m.listRow(idx, " "+mark+" "+it.Title+"  "+faint.Render(it.ShortID)))
			idx++
		}
	}
	return scrollWindow(out, curLine, curHead, height)
}

// plans returns open tasks with a written plan, newest first within each
// project group.
func (m *Model) plans() []api.Item {
	var out []api.Item
	for _, it := range m.items {
		if it.Type != "task" || !it.Plan || it.Column == "done" || (m.space != "" && !hasSpace(it, m.space)) {
			continue
		}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b api.Item) int { return b.Updated.Compare(a.Updated) })
	return flattenGroups(display.GroupByProject(out, func(it api.Item) string { return it.Links["repo"] }))
}

func (m *Model) plansLines(height int) []string {
	plans := m.plans()
	if len(plans) == 0 {
		return []string{faint.Render("No plans yet. A task with a \"## Plan\" section, or a plan from another tool, shows up here.")}
	}
	now := m.clk.Now()
	out := []string{bold.Render("Plans")}
	groups := display.GroupByProject(plans, func(it api.Item) string { return it.Links["repo"] })
	grouped := display.HasLinked(groups)
	idx := 0
	curLine, curHead := 0, -1
	for _, g := range groups {
		groupHead := -1
		if grouped {
			out = append(out, "")
			groupHead = len(out)
			out = append(out, projectHeader(g.Name, g.Path, m.home, m.width))
		} else if len(out) == 1 {
			out = append(out, "")
		}
		for _, p := range g.Items {
			by := p.Author
			if by == "" {
				by = "you"
			}
			meta := fit("by "+by, 14) + fmt.Sprintf("%4s", age(now, p.Updated))
			if b := p.Links["branch"]; b != "" {
				meta = fit(b, 16) + "  " + meta
			}
			titleW := max(20, m.width-2-ansi.StringWidth(meta)-4)
			text := " " + fit(glyph(p.State)+" "+p.Title, titleW) + "  " + faint.Render(meta)
			if idx == m.sel {
				curLine, curHead = len(out), groupHead
			}
			out = append(out, m.listRow(idx, text))
			idx++
		}
	}
	return scrollWindow(out, curLine, curHead, height)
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

func resumeLines(r api.Resume, home string) []string {
	out := []string{bold.Render("Pick up where you left off: " + r.Task.Title), ""}
	if r.Repo != "" {
		out = append(out, "Project           "+display.ShortPath(r.Repo, home))
	}
	if r.Breadcrumb != "" {
		out = append(out, "Where you got to  "+r.Breadcrumb)
	}
	if r.Branch != "" {
		line := "Branch            " + r.Branch
		if r.Worktree != "" {
			line += faint.Render("  in " + display.ShortPath(r.Worktree, home))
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
