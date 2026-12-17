package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// herdBin is the herd binary built once for every test.
var herdBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "herd-browser-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	herdBin = filepath.Join(dir, "herd")
	build := exec.Command("go", "build", "-o", herdBin, "./cmd/herd")
	build.Dir = filepath.Join("..", "..")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "building herd:", err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// herd is one running daemon with its web UI.
type herd struct {
	t    *testing.T
	base string
	repo string
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Herd Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Herd Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// startHerd runs a daemon on a fresh home with one watched repo and the
// web UI on a free port.
func startHerd(t *testing.T) *herd {
	t.Helper()
	// A short home: the daemon's socket path must fit in 104 bytes.
	home, err := os.MkdirTemp("/tmp", "hb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	repo := filepath.Join(t.TempDir(), "herd")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("herd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "first")
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	cfg := fmt.Sprintf(`web:
  enabled: true
  addr: %s
git:
  repos: [%s]
modules:
  auto_record: true
  worktrees_and_stashes: true
  timebox: true
  quick_capture: true
  session_resume: true
  handoff: true
spaces:
  work: []
`, addr, repo)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, herdBin, "daemon")
	cmd.Env = append(os.Environ(), "HERD_HOME="+home)
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("daemon log:\n%s", logs.String())
		}
	})
	h := &herd{t: t, base: "http://" + addr, repo: repo}
	for i := 0; ; i++ {
		res, err := http.Get(h.base + "/v1/health")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				break
			}
		}
		if i > 200 {
			t.Fatalf("daemon never answered: %v\n%s", err, logs.String())
		}
		<-time.After(50 * time.Millisecond) //nolint:forbidigo // waiting on a real process
	}
	return h
}

// call sends a request to the daemon's API as the page would.
func (h *herd) call(method, path string, body any, out any) {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.base+path, r)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		h.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			h.t.Fatal(err)
		}
	}
}

type item struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// add makes a task and moves it through states, a comma-separated path
// such as "moving,done", since Herd only allows real transitions.
func (h *herd) add(title, state string, links map[string]string) item {
	h.t.Helper()
	var it item
	h.call("POST", "/v1/items", map[string]any{"title": title, "links": links}, &it)
	for st := range strings.SplitSeq(state, ",") {
		if st != "" {
			h.call("POST", "/v1/items/"+it.ID+"/move", map[string]string{"state": st}, &it)
		}
	}
	return it
}

func (h *herd) get(id string) item {
	h.t.Helper()
	var it item
	h.call("GET", "/v1/items/"+id, nil, &it)
	return it
}

func (h *herd) find(title string) (item, bool) {
	h.t.Helper()
	var all []item
	h.call("GET", "/v1/items", nil, &all)
	for _, it := range all {
		if it.Title == title {
			return it, true
		}
	}
	return item{}, false
}

// seed fills the board the way a real week looks.
func (h *herd) seed() map[string]item {
	h.t.Helper()
	repo := map[string]string{"repo": h.repo}
	out := map[string]item{
		"cart":   h.add("Fix the cart total rounding", "", map[string]string{"repo": h.repo, "branch": "fix/cart-rounding"}),
		"search": h.add("Search results page", "planned", repo),
		"fonts":  h.add("Try the new terminal font", "", nil),
		"auth":   h.add("Move auth to the new session store", "moving", map[string]string{"repo": h.repo, "branch": "feat/sessions"}),
		"review": h.add("Review Sam's migration PR", "moving,needs_you", repo),
		"docs":   h.add("Write the release notes", "moving,done", nil),
	}
	h.call("PATCH", "/v1/items/"+out["auth"].ID, map[string]string{"breadcrumb": "Next step is the expiry job"}, nil)
	var n item
	h.call("POST", "/v1/items", map[string]any{"type": "note", "title": "Rounding happens before tax", "parent": out["cart"].ID}, &n)
	h.call("POST", "/v1/capture", map[string]string{"text": "Look at htmx for the admin pages"}, nil)
	return out
}

// page is a browser tab on the web UI that records every console error
// and uncaught exception, including CSP violations.
type page struct {
	t      *testing.T
	ctx    context.Context
	mu     sync.Mutex
	errors []string
}

func open(t *testing.T, h *herd, width, height int64) *page {
	t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(int(width), int(height)))
	if path := os.Getenv("CHROME"); path != "" {
		opts = append(opts, chromedp.ExecPath(path))
	}
	actx, cancelA := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancelC := chromedp.NewContext(actx)
	ctx, cancelT := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(func() { cancelT(); cancelC(); cancelA() })
	p := &page{t: t, ctx: ctx}
	chromedp.ListenTarget(ctx, func(ev any) {
		p.mu.Lock()
		defer p.mu.Unlock()
		switch e := ev.(type) {
		case *runtime.EventExceptionThrown:
			p.errors = append(p.errors, "exception: "+e.ExceptionDetails.Error())
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.APITypeError || e.Type == runtime.APITypeWarning {
				var parts []string
				for _, a := range e.Args {
					parts = append(parts, string(a.Value)+a.Description)
				}
				p.errors = append(p.errors, "console: "+strings.Join(parts, " "))
			}
		case *log.EventEntryAdded:
			if e.Entry.Level == log.LevelError || e.Entry.Level == log.LevelWarning {
				p.errors = append(p.errors, fmt.Sprintf("log %s: %s %s", e.Entry.Source, e.Entry.Text, e.Entry.URL))
			}
		}
	})
	if err := chromedp.Run(ctx, log.Enable(), runtime.Enable()); err != nil {
		if strings.Contains(err.Error(), "executable file not found") {
			t.Skip("Chrome is not installed; set CHROME to its path")
		}
		t.Fatal(err)
	}
	p.run(chromedp.Navigate(h.base + "/"))
	p.waitFor(".top")
	return p
}

func (p *page) run(actions ...chromedp.Action) {
	p.t.Helper()
	if err := chromedp.Run(p.ctx, actions...); err != nil {
		p.t.Fatalf("%v (errors so far: %v)", err, p.errors)
	}
}

func (p *page) waitFor(sel string) {
	p.t.Helper()
	p.run(chromedp.WaitVisible(sel, chromedp.ByQuery))
}

func (p *page) waitGone(sel string) {
	p.t.Helper()
	p.run(chromedp.WaitNotPresent(sel, chromedp.ByQuery))
}

// keys types into whatever has focus, the way a person does: each key is
// one keyDown carrying its text, then a keyUp, so a handler that calls
// preventDefault on keydown stops the character as it would in Chrome.
// (chromedp.KeyEvent sends the character as a separate event.)
func (p *page) keys(keys ...string) {
	p.t.Helper()
	for _, k := range keys {
		for _, r := range k {
			p.run(press(r))
		}
	}
}

func press(r rune) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		for _, ev := range kb.Encode(r) {
			switch ev.Type {
			case input.KeyChar:
				continue
			case input.KeyDown:
				if r == '\r' || r == '\n' {
					ev = ev.WithText("\r")
				} else if unicode.IsPrint(r) {
					ev = ev.WithText(string(r)).WithUnmodifiedText(string(r))
				}
			}
			if err := ev.Do(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func (p *page) eval(js string, out any) {
	p.t.Helper()
	p.run(chromedp.Evaluate(js, out))
}

// focused describes the element with focus.
func (p *page) focused() string {
	var s string
	p.eval(`(() => { const e = document.activeElement; return e ? e.tagName + "." + e.className + " " + (e.closest(".card,.row-item,.sheet,.dialog")?.className || "") + " " + (e.textContent || "").slice(0, 60) : "" })()`, &s)
	return s
}

func (p *page) text(sel string) string {
	p.t.Helper()
	var s string
	p.run(chromedp.Text(sel, &s, chromedp.ByQuery))
	return s
}

// noErrors fails the test if the page logged an error or warning.
func (p *page) noErrors() {
	p.t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.errors {
		p.t.Errorf("page reported %s", e)
	}
}

// shot saves a screenshot when HERD_SHOTS names a folder.
func (p *page) shot(name string) {
	dir := os.Getenv("HERD_SHOTS")
	if dir == "" {
		return
	}
	<-time.After(300 * time.Millisecond) //nolint:forbidigo // let animations settle
	var buf []byte
	p.run(chromedp.FullScreenshot(&buf, 92))
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, name+".jpg"), buf, 0o644)
}

// eventually polls cond until it holds; the page redraws on the next
// frame after the live feed reports a change.
func (p *page) eventually(what string, cond func() bool) {
	p.t.Helper()
	for i := 0; i < 100; i++ {
		if cond() {
			return
		}
		<-time.After(50 * time.Millisecond) //nolint:forbidigo // waiting on a real browser
	}
	p.t.Fatalf("never: %s (focus: %s)", what, p.focused())
}

func TestTheBoardLoadsWithoutErrorsAndFocusesACard(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card")
	p.eventually("a card has focus", func() bool { return strings.Contains(p.focused(), "card-main") })
	var cols []int
	p.eval(`[...document.querySelectorAll(".col")].map((c) => c.querySelectorAll(".card").length)`, &cols)
	if len(cols) != 3 || cols[0] != 3 || cols[1] != 2 || cols[2] != 1 {
		t.Errorf("cards per column = %v, want [3 2 1]", cols)
	}
	if got := p.text(".c-doing"); !strings.Contains(got, "Next step is the expiry job") {
		t.Errorf("doing column lacks the breadcrumb: %q", got)
	}
	p.shot("board")
	p.run(emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "light"}}))
	p.shot("board-light")
	p.keys(kb.Enter)
	p.waitFor(".sheet")
	p.shot("sheet-light")
	p.noErrors()
}

func TestTheKeyboardMovesOpensAndShiftsTasks(t *testing.T) {
	h := startHerd(t)
	seeded := h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	// Start in Doing; h goes to Todo, g to its first card.
	p.keys("h", "g")
	p.eventually("a Todo card is selected", func() bool {
		return strings.Contains(p.focused(), "s-captured") || strings.Contains(p.focused(), "s-planned")
	})
	first := p.text(".card.is-sel .card-title")
	p.keys("j")
	p.eventually("j selects the next card", func() bool { return p.text(".card.is-sel .card-title") != first })
	p.keys("k")
	p.eventually("k goes back and focus follows", func() bool { return strings.Contains(p.focused(), first) })
	// Open the cart task by selecting it, wherever the board put it.
	for i := 0; i < 3 && p.text(".card.is-sel .card-title") != "Fix the cart total rounding"; i++ {
		p.keys("j")
		<-time.After(60 * time.Millisecond) //nolint:forbidigo // one frame
	}
	p.eventually("focus is on the cart task", func() bool { return strings.Contains(p.focused(), "Fix the cart total rounding") })
	p.keys(kb.Enter)
	p.waitFor(".sheet")
	p.eventually("focus moves into the sheet", func() bool { return strings.Contains(p.focused(), "sheet") })
	if got := p.text(".sheet"); !strings.Contains(got, "Rounding happens before tax") || !strings.Contains(got, "fix/cart-rounding") {
		t.Errorf("sheet lacks the note or branch: %q", got)
	}
	p.shot("sheet")
	p.keys(kb.Escape)
	p.waitGone(".sheet")
	p.eventually("focus returns to the card", func() bool { return strings.Contains(p.focused(), "Fix the cart total rounding") })

	p.keys(">")
	p.eventually("> starts the task", func() bool { return h.get(seeded["cart"].ID).State == "moving" })
	p.eventually("the card is in Doing", func() bool { return strings.Contains(p.text(".c-doing"), "Fix the cart total rounding") })
	p.eventually("the moved card keeps the selection", func() bool { return strings.Contains(p.text(".card.is-sel"), "Fix the cart total rounding") })
	p.keys("!")
	p.eventually("! marks it as needing you", func() bool { return h.get(seeded["cart"].ID).State == "needs_you" })
	p.noErrors()
}

func TestThePaletteFindsATaskAndRunsCommands(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("/")
	p.waitFor(".d-chooser")
	p.keys("sessn")
	p.eventually("the fuzzy match is on top", func() bool { return strings.Contains(p.text(".opt.on"), "Move auth to the new session store") })
	p.shot("palette")
	p.keys(kb.Enter)
	p.waitFor(".sheet")
	if got := p.text("#sheet-title"); got != "Move auth to the new session store" {
		t.Errorf("sheet title %q", got)
	}
	p.keys(kb.Escape)
	p.waitGone(".sheet")

	p.keys("/")
	p.waitFor(".d-chooser")
	p.keys(">notes")
	p.eventually("> lists commands", func() bool { return strings.Contains(p.text(".opt.on"), "Notes") })
	p.keys(kb.Enter)
	p.waitFor(".v-notes")
	p.noErrors()
}

func TestAddingATaskFromTheKeyboard(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("a")
	p.waitFor(".d-prompt")
	p.keys("Ship the invoice export")
	p.shot("add")
	p.keys(kb.Enter)
	p.waitGone(".d-prompt")
	p.eventually("the task exists", func() bool { _, ok := h.find("Ship the invoice export"); return ok })
	p.eventually("the card appears", func() bool { return strings.Contains(p.text(".c-todo"), "Ship the invoice export") })
	p.noErrors()
}

func TestHelpListsTheKeysAndTrapsFocus(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("?")
	p.waitFor(".d-help")
	if got := p.text(".d-help"); !strings.Contains(got, "Move right") || !strings.Contains(got, "Park, with a return date") {
		t.Errorf("help lacks keys: %q", got)
	}
	p.shot("help")
	for i := 0; i < 3; i++ {
		p.keys(kb.Tab)
		if f := p.focused(); !strings.Contains(f, "dialog") {
			t.Fatalf("Tab left the dialog: %s", f)
		}
	}
	p.keys(kb.Escape)
	p.waitGone(".d-help")
	p.noErrors()
}

func TestDraggingACardToAnotherColumnMovesIt(t *testing.T) {
	h := startHerd(t)
	seeded := h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	var ok bool
	p.eval(`(() => {
		const card = [...document.querySelectorAll(".c-todo .card")].find((c) => c.textContent.includes("Search results page"));
		const col = document.querySelector(".c-doing");
		const dt = new DataTransfer();
		card.dispatchEvent(new DragEvent("dragstart", { bubbles: true, dataTransfer: dt }));
		setTimeout(() => {
			col.dispatchEvent(new DragEvent("dragover", { bubbles: true, cancelable: true, dataTransfer: dt }));
			col.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: dt }));
		}, 50);
		return true;
	})()`, &ok)
	p.eventually("the drop starts the task", func() bool { return h.get(seeded["search"].ID).State == "moving" })
	p.noErrors()
}

func TestEveryViewRendersCleanly(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	for _, v := range []struct{ key, sel, name string }{
		{"2", ".v-plans", "plans"},
		{"3", ".v-notes", "notes"},
		{"4", ".v-loose", "loose"},
		{"5", ".v-noticed", "noticed"},
		{"6", ".v-recap", "recap"},
		{",", ".v-settings", "settings"},
		{"1", ".v-board", "board-again"},
	} {
		p.keys(v.key)
		p.waitFor(v.sel)
		<-time.After(150 * time.Millisecond) //nolint:forbidigo // let the view's own load land
		p.shot("view-" + v.name)
	}
	p.noErrors()
}

func TestNotesCanBeHandledFromTheKeyboard(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("3")
	p.waitFor(".v-notes .row-item")
	p.eventually("a note row has focus", func() bool { return strings.Contains(p.focused(), "row-main") })
	p.keys("g")
	p.eventually("the inbox note is selected", func() bool {
		return strings.Contains(p.text(".row-item.is-sel"), "Look at htmx for the admin pages")
	})
	p.keys("p")
	p.eventually("p makes it a task", func() bool {
		var all []struct {
			Title string `json:"title"`
			Type  string `json:"type"`
		}
		h.call("GET", "/v1/items", nil, &all)
		for _, it := range all {
			if it.Title == "Look at htmx for the admin pages" {
				return it.Type == "task"
			}
		}
		return false
	})
	p.noErrors()
}

func TestOnAPhoneOneColumnShowsAtATime(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 390, 844)
	p.waitFor(".col-tabs")
	var visible []string
	p.eval(`[...document.querySelectorAll(".col")].filter((c) => c.offsetParent !== null).map((c) => c.className)`, &visible)
	if len(visible) != 1 || !strings.Contains(visible[0], "c-doing") {
		t.Errorf("visible columns %v, want only Doing", visible)
	}
	p.shot("phone")
	p.noErrors()
}

func TestPlansListsOnlyOpenTasksWithWrittenPlans(t *testing.T) {
	h := startHerd(t)
	seeded := h.seed()
	for _, name := range []string{"search", "auth", "docs"} {
		patch := map[string]any{"body": "## Plan\n\n- Write a test\n"}
		if name == "search" {
			patch["spaces"] = []string{"work"}
		}
		h.call("PATCH", "/v1/items/"+seeded[name].ID, patch, nil)
	}
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("2")
	p.waitFor(".v-plans .row-item")
	var titles []string
	p.eval(`[...document.querySelectorAll('.v-plans .row-item .title')].map(el => el.textContent).sort()`, &titles)
	if got := strings.Join(titles, ", "); got != "Move auth to the new session store, Search results page" {
		t.Fatalf("plan titles = %q", got)
	}
	p.keys(kb.Enter)
	p.waitFor(".sheet")
	if got := p.text(".sheet"); !strings.Contains(got, "Write a test") {
		t.Errorf("detail is missing the plan: %s", got)
	}
	p.keys(kb.Escape)
	p.waitGone(".sheet")
	p.keys("s")
	p.eventually("Plans filters to the Work space", func() bool {
		p.eval(`[...document.querySelectorAll('.v-plans .row-item .title')].map(el => el.textContent)`, &titles)
		return strings.Join(titles, ", ") == "Search results page"
	})
	p.noErrors()
}

func TestEverySelectShowsItsValueAfterRedraws(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("6")
	p.waitFor(".v-recap select")
	p.keys("1", "6")
	p.waitFor(".v-recap select")
	<-time.After(200 * time.Millisecond) //nolint:forbidigo // a few redraws
	var blank []string
	p.eval(`[...document.querySelectorAll("select")].filter((s) => s.selectedIndex < 0).map((s) => s.closest("label")?.textContent || s.outerHTML.slice(0, 80))`, &blank)
	if len(blank) > 0 {
		t.Errorf("selects showing nothing: %v", blank)
	}
	p.noErrors()
}

func TestParkingAsksForAReturnDate(t *testing.T) {
	h := startHerd(t)
	seeded := h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("h", "g")
	p.eventually("a Todo card has focus", func() bool {
		return strings.Contains(p.focused(), "Todo") || strings.Contains(p.focused(), "s-captured") || strings.Contains(p.focused(), "s-planned")
	})
	title := p.text(".card.is-sel .card-title")
	p.keys("z")
	p.waitFor(".d-prompt input[type=date]")
	p.shot("park")
	p.run(chromedp.Click(".d-prompt .row button", chromedp.ByQuery)) // "In a week"
	p.eventually("focus returns to the date", func() bool { return strings.Contains(p.focused(), "INPUT") })
	p.keys(kb.Enter)
	p.eventually("the prompt closes", func() bool {
		var n int
		p.eval(`document.querySelectorAll(".d-prompt").length`, &n)
		return n == 0
	})
	var parked struct {
		State     string `json:"state"`
		ParkUntil string `json:"park_until"`
	}
	p.eventually("it is parked with a date", func() bool {
		it, _ := h.find(title)
		h.call("GET", "/v1/items/"+it.ID, nil, &parked)
		return parked.State == "parked" && parked.ParkUntil != ""
	})
	_ = seeded
	p.noErrors()
}

func TestTheBoardFollowsTheLiveFeed(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.eventually("the live dot is on", func() bool {
		var on bool
		p.eval(`document.querySelector(".live.on") !== null`, &on)
		return on
	})
	h.add("Added from the terminal", "moving", nil)
	p.eventually("the new card appears without a reload", func() bool { return strings.Contains(p.text(".c-doing"), "Added from the terminal") })
	p.noErrors()
}

func TestEditingSavesWithModEnter(t *testing.T) {
	h := startHerd(t)
	seeded := h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	p.keys("e")
	p.waitFor(".sheet form.edit")
	p.eventually("the title field has focus", func() bool { return strings.HasPrefix(p.focused(), "INPUT") })
	p.run(chromedp.SetValue(".sheet [name=breadcrumb]", "Waiting on Sam's reply", chromedp.ByQuery))
	p.run(chromedp.KeyEvent("\r", chromedp.KeyModifiers(input.ModifierCtrl)))
	p.eventually("the breadcrumb is saved", func() bool {
		for _, k := range []string{"review", "auth"} {
			var it struct {
				Breadcrumb string `json:"breadcrumb"`
			}
			h.call("GET", "/v1/items/"+seeded[k].ID, nil, &it)
			if it.Breadcrumb == "Waiting on Sam's reply" {
				return true
			}
		}
		return false
	})
	p.noErrors()
}

func TestATimeBoxStartsAndStopsFromTheKeyboard(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".card.is-sel")
	title := p.text(".card.is-sel .card-title")
	p.keys("b")
	p.waitFor(".timebox.running")
	if got := p.text(".timebox"); !strings.Contains(got, title) || !strings.Contains(got, "25:00") && !strings.Contains(got, "24:5") {
		t.Errorf("time box pill = %q", got)
	}
	p.shot("timebox")
	p.keys("B")
	p.waitGone(".timebox")
	p.noErrors()
}

func TestTheNudgeIsAnsweredFromTheKeyboard(t *testing.T) {
	h := startHerd(t)
	h.seed()
	p := open(t, h, 1400, 900)
	p.waitFor(".nudge")
	p.keys("n")
	p.waitFor(".nudge.keys")
	p.keys("k") // keep going
	p.eventually("the nudge is answered", func() bool {
		var n struct {
			Nudge *struct{ Question string } `json:"nudge"`
		}
		h.call("GET", "/v1/nudge", nil, &n)
		return n.Nudge == nil || !strings.Contains(n.Nudge.Question, "Review Sam's migration PR")
	})
	p.noErrors()
}
