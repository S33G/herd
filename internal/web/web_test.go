package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestThePageUsesOnlyEndpointsTheAPIHas(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	js := do(t, h, http.MethodGet, "/app.js", "127.0.0.1:7070", nil).Body.String()
	for _, path := range []string{
		"/v1/board", "/v1/events", "/v1/nudge", "/v1/loose-ends", "/v1/loose-ends/dismiss-repo",
		"/v1/items", "/move", "/undo", "/answer", "/export",
		"/v1/churn", "/v1/graph", "/v1/conflicts", "/resolve", "/v1/drift",
		"/v1/search", "/v1/capture", "/promote", "/file", "/v1/auto", "/keep",
		"/dismiss", "/link", "/v1/timeboxes", "/timebox", "/resume", "/v1/recap",
		"/v1/config", "/v1/projects", "/v1/projects/watch", "/v1/projects/unwatch",
		"/v1/projects/unhide", "/v1/projects/pin", "/v1/debug", "/v1/restart", "/v1/rescan",
	} {
		if !strings.Contains(js, path) {
			t.Errorf("app.js never calls %s", path)
		}
	}
	for _, fn := range []string{
		"function shortPath", "function groupByProject",
		"function ageTier", "function applyConfig",
		"function copyPlan", "function copyPlanPath", "function showSpinner",
		"loose_end.removed", "config.changed",
	} {
		if !strings.Contains(js, fn) {
			t.Errorf("app.js lacks %q", fn)
		}
	}
	if strings.Contains(js, "Send to…") {
		t.Error("app.js should replace Send to dropdown with simple copy buttons")
	}
}

func TestThePageHasAllViewsAndControls(t *testing.T) {
	h := web.Handler(fakeAPI, web.Options{Addr: "127.0.0.1:7070"})
	html := do(t, h, http.MethodGet, "/", "127.0.0.1:7070", nil).Body.String()
	for _, want := range []string{
		`id="view-board"`, `id="view-graph"`, `id="view-notes"`,
		`id="view-loose"`, `id="view-noticed"`, `id="view-recap"`,
		`id="view-settings"`, `id="search"`, `id="search-chips"`,
		`id="parked"`, `id="drawer"`, `id="shortcuts"`, `id="timebox-bar"`,
		`id="herd-spinner"`, `id="settings-save-restart"`, `id="board-empty"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html lacks %s", want)
		}
	}
	css := do(t, h, http.MethodGet, "/app.css", "127.0.0.1:7070", nil).Body.String()
	for _, want := range []string{`[data-age="fresh"]`, `[data-age="aging"]`, `[data-age="stale"]`, `.leaving`, `.settings-grid`, `.herd-spinner`} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css lacks %s", want)
		}
	}
}
