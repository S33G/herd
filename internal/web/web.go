// Package web is Herd's optional web UI: one small page, embedded in the
// binary, that shows the board and follows the daemon's live feed. It
// mounts the same JSON API the TUI and CLI use under /v1, so every front
// end sees the same state.
//
// The page is meant for localhost, a tailnet address or your own reverse
// proxy. Because a browser will send requests to a localhost port from
// any site, the handler refuses requests for a host it wasn't told about
// (DNS rebinding) and changes that don't come from the page itself.
package web

import (
	"embed"
	"net"
	"net/http"
	"net/url"
	"strings"
)

//go:embed static
var static embed.FS

// Options configure the web UI.
type Options struct {
	Addr  string   // the address it listens on, such as 127.0.0.1:7070
	Hosts []string // other names it is reached by, such as a tailnet name
}

// pages are the files the page is made of, with their content types,
// fixed here rather than read from the OS's table, which differs between
// machines. Nothing else is served.
var pages = map[string]string{
	"/":        "text/html; charset=utf-8",
	"/app.js":  "text/javascript; charset=utf-8",
	"/app.css": "text/css; charset=utf-8",
	"/dom.js":  "text/javascript; charset=utf-8",
	"/lib.js":  "text/javascript; charset=utf-8",
}

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Handler serves the page, its files, and api under /v1.
func Handler(api http.Handler, o Options) http.Handler {
	body := map[string][]byte{}
	for p := range pages {
		name := "static/" + strings.TrimPrefix(p, "/")
		if p == "/" {
			name = "static/index.html"
		}
		body[p], _ = static.ReadFile(name) // embedded, so always there
	}
	allowed := allowedHosts(o)
	mux := http.NewServeMux()
	mux.Handle("/v1/", api)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ct, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(body[r.URL.Path])
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if !allowed[strings.ToLower(r.Host)] {
			http.Error(w, "herd: unknown host; add it to web.hosts in config.yaml", http.StatusForbidden)
			return
		}
		if changes(r.Method) && !sameOrigin(r) {
			http.Error(w, "herd: changes must come from the Herd page itself", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func changes(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// sameOrigin trusts the browser's fetch metadata when it sends it, and
// otherwise needs an Origin naming this host.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin"
	}
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// allowedHosts lists the Host headers the page answers to: its address,
// the loopback names for the same port when it listens on loopback, and
// any names configured.
func allowedHosts(o Options) map[string]bool {
	out := map[string]bool{strings.ToLower(o.Addr): true}
	if host, port, err := net.SplitHostPort(o.Addr); err == nil {
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			for _, n := range []string{"localhost", "127.0.0.1", "[::1]"} {
				out[n+":"+port] = true
			}
		}
	}
	for _, h := range o.Hosts {
		out[strings.ToLower(h)] = true
	}
	return out
}
