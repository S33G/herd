package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
	"herd/internal/index"
	"herd/internal/state"
	"herd/internal/store/fsstore"
	"herd/internal/web"
)

// fakeAPI answers every request with its method and path.
var fakeAPI = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, "api "+r.Method+" "+r.URL.Path)
})

func do(t *testing.T, h http.Handler, method, target, host string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestThePageAndItsFilesAreServed(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	for path, want := range map[string]string{
		"/":        "text/html; charset=utf-8",
		"/app.js":  "text/javascript; charset=utf-8",
		"/app.css": "text/css; charset=utf-8",
		"/dom.js":  "text/javascript; charset=utf-8",
		"/lib.js":  "text/javascript; charset=utf-8",
	} {
		rec := do(t, h, http.MethodGet, path, "127.0.0.1:7070", nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != want {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Errorf("%s: CSP %q", path, csp)
		}
	}
	if rec := do(t, h, http.MethodGet, "/nope.txt", "127.0.0.1:7070", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("missing file: %d", rec.Code)
	}
}

func TestTheAPIIsMountedUnderV1(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	rec := do(t, h, http.MethodGet, "/v1/board", "127.0.0.1:7070", nil)
	if rec.Body.String() != "api GET /v1/board" {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}
	rec = do(t, h, http.MethodPost, "/v1/items", "127.0.0.1:7070", map[string]string{"Origin": "http://127.0.0.1:7070"})
	if rec.Body.String() != "api POST /v1/items" {
		t.Fatalf("same-origin post: %d %q", rec.Code, rec.Body)
	}
}

func TestOtherHostsAreRefused(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070", Hosts: []string{"herd.example.ts.net"}})
	for host, want := range map[string]int{
		"127.0.0.1:7070":      http.StatusOK,
		"localhost:7070":      http.StatusOK,
		"herd.example.ts.net": http.StatusOK,
		"evil.example:7070":   http.StatusForbidden, // DNS rebinding
	} {
		if rec := do(t, h, http.MethodGet, "/v1/board", host, nil); rec.Code != want {
			t.Errorf("host %s: %d, want %d", host, rec.Code, want)
		}
	}
}

func TestCrossSiteChangesAreRefused(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	cases := []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"no origin", nil, http.StatusForbidden},
		{"another site", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"another port", map[string]string{"Origin": "http://127.0.0.1:9999"}, http.StatusForbidden},
		{"same origin by fetch metadata", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"cross-site by fetch metadata", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "http://127.0.0.1:7070"}, http.StatusForbidden},
	}
	for _, c := range cases {
		if rec := do(t, h, http.MethodPost, "/v1/items/x/move", "127.0.0.1:7070", c.header); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, rec.Code, c.want)
		}
	}
}

// get fetches one of the page's files through the handler.
func get(t *testing.T, path string) string {
	t.Helper()
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	rec := do(t, h, http.MethodGet, path, "127.0.0.1:7070", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d", path, rec.Code)
	}
	return rec.Body.String()
}

// scripts are the page's JavaScript files.
var scripts = []string{"/app.js", "/dom.js", "/lib.js"}

func TestEveryModuleThePageImportsIsServed(t *testing.T) {
	imports := regexp.MustCompile(`(?m)^\s*import\b[^"]*"([^"]+)"`)
	html := get(t, "/")
	for _, src := range regexp.MustCompile(`src="([^"]+)"`).FindAllStringSubmatch(html, -1) {
		get(t, src[1])
	}
	for _, js := range scripts {
		for _, m := range imports.FindAllStringSubmatch(get(t, js), -1) {
			get(t, m[1])
		}
	}
}

// apiCall matches api("METHOD", path, ...) where path is a string, a
// template string or itemPath(it[, "/rest"]).
var apiCall = regexp.MustCompile("api\\(\"(GET|POST|PUT|PATCH|DELETE)\",\\s*(\"[^\"]*\"|`[^`]*`|itemPath\\([^,)]*(?:,\\s*\"([^\"]*)\")?\\))")

// callsIn lists the method and path of every API call app.js makes, with
// each interpolated part replaced by "x" and any query string dropped.
func callsIn(t *testing.T, js string) [][2]string {
	t.Helper()
	interp := regexp.MustCompile(`\$\{[^}]*\}`)
	var out [][2]string
	for _, m := range apiCall.FindAllStringSubmatch(js, -1) {
		path := m[2]
		switch {
		case strings.HasPrefix(path, "itemPath("):
			path = "/v1/items/x" + m[3]
		default:
			path = interp.ReplaceAllString(path[1:len(path)-1], "x")
		}
		path, _, _ = strings.Cut(path, "?")
		out = append(out, [2]string{m[1], path})
	}
	if n := strings.Count(js, "api(\""); n != len(out) {
		t.Fatalf("found %d api(...) calls but understood only %d; keep paths literal", n, len(out))
	}
	return out
}

func newAPI(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	st, err := fsstore.Open(filepath.Join(dir, "items"))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	sdb, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sdb.Close() })
	clk := clock.NewFake(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	co, err := core.New(t.Context(), core.Options{Clock: clk, Store: st, Index: ix, State: sdb})
	if err != nil {
		t.Fatal(err)
	}
	return api.NewServer(co, clk, "test")
}

func TestThePageUsesOnlyEndpointsTheAPIHas(t *testing.T) {
	js := get(t, "/app.js")
	calls := callsIn(t, js)
	if len(calls) < 20 {
		t.Fatalf("only %d calls found", len(calls))
	}
	srv := newAPI(t)
	seen := map[[2]string]bool{}
	for _, c := range calls {
		if seen[c] {
			continue
		}
		seen[c] = true
		req := httptest.NewRequest(c[0], c[1], strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		// The mux's own replies, not a handler's, mean no route matched.
		if rec.Code == http.StatusMethodNotAllowed || rec.Body.String() == "404 page not found\n" {
			t.Errorf("app.js calls %s %s, which the API doesn't have (%d)", c[0], c[1], rec.Code)
		}
	}
	for _, want := range []string{`new EventSource("/v1/events")`, `"/v1/snapshot`, `"item.started"`, `"item.finished"`, `"item.swept"`, `"item.returned"`} {
		if !strings.Contains(js, want) && !strings.Contains(js, strings.TrimPrefix(want, `"`)) {
			t.Errorf("app.js lacks %s", want)
		}
	}
}

func TestThePageKeepsToTheContentSecurityPolicy(t *testing.T) {
	html := get(t, "/")
	for _, bad := range []*regexp.Regexp{
		regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]`), // inline script
		regexp.MustCompile(`<style\b`),
		regexp.MustCompile(`\sstyle=`),
		regexp.MustCompile(`\son[a-z]+=`),
	} {
		if m := bad.FindString(html); m != "" {
			t.Errorf("index.html: %q is blocked by the CSP", m)
		}
	}
	for _, tag := range regexp.MustCompile(`<script\b[^>]*>`).FindAllString(html, -1) {
		if !strings.Contains(tag, " src=") {
			t.Errorf("index.html: %s has no src, so the CSP blocks it", tag)
		}
	}
	for _, path := range scripts {
		js := get(t, path)
		for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", `setAttribute("style"`, "cssText", "eval(", "new Function", "document.write"} {
			if strings.Contains(js, bad) {
				t.Errorf("%s uses %s", path, bad)
			}
		}
	}
}

func TestThePageIsBuiltForKeyboardsAndScreenReaders(t *testing.T) {
	html := get(t, "/")
	for _, want := range []string{`lang="en-GB"`, `class="skip"`, `aria-live="polite"`, `name="viewport"`} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	css := get(t, "/app.css")
	for _, want := range []string{":focus-visible", "prefers-reduced-motion", "prefers-color-scheme: dark", ".sr-only"} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css lacks %s", want)
		}
	}
	js := get(t, "/app.js")
	for _, want := range []string{`role: "dialog"`, `"aria-modal"`, "inert", `tabindex: sel ? "0" : "-1"`, "announce("} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %s", want)
		}
	}
	if strings.Contains(js, "window.confirm") || strings.Contains(js, "confirm(\"") {
		t.Error("app.js should confirm in the page, not with window.confirm")
	}
}

// TestTheScriptHelpersPass runs the node tests for lib.js when node is
// installed; the helpers are pure, so no browser is needed.
func TestTheScriptHelpersPass(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	files, _ := filepath.Glob(filepath.Join("jstest", "*.test.mjs"))
	if len(files) == 0 {
		t.Fatal("no tests in jstest/")
	}
	cmd := exec.CommandContext(t.Context(), node, append([]string{"--test"}, files...)...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}
