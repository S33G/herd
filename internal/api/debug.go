package api

import (
	"net/http"
	"os"
	"time"

	"herd/internal/contract"
)

// LogEntry is one timestamped daemon log line returned by GET /v1/debug.
type LogEntry struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// DebugHooks connects the API's debug and restart endpoints to the running
// daemon.
type DebugHooks struct {
	Home    string
	Logs    func() []LogEntry
	Restart func()
}

// DebugInfo is returned by GET /v1/debug.
type DebugInfo struct {
	Version    string     `json:"version"`
	Started    time.Time  `json:"started"`
	PID        int        `json:"pid"`
	Home       string     `json:"home,omitempty"`
	Web        string     `json:"web,omitempty"`
	Items      int        `json:"items"`
	Repos      int        `json:"repos"`
	LooseEnds  int        `json:"loose_ends"`
	CanRestart bool       `json:"can_restart"`
	Logs       []LogEntry `json:"logs"`
}

// SetDebug attaches daemon logs and restart hooks to the API server. Call
// before serving.
func (s *Server) SetDebug(h DebugHooks) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.debug = h
}

func (s *Server) debugInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s.cfgMu.RLock()
	h := s.debug
	home := s.home
	s.cfgMu.RUnlock()
	if h.Home != "" {
		home = h.Home
	}

	all, _ := s.core.List(ctx, contract.Filter{})
	repos, _ := s.core.Repos(ctx)
	les, _ := s.core.LooseEnds(ctx)

	var logs []LogEntry
	if h.Logs != nil {
		logs = h.Logs()
	}
	if logs == nil {
		logs = []LogEntry{}
	}

	reply(w, http.StatusOK, DebugInfo{
		Version:    s.version,
		Started:    s.started,
		PID:        os.Getpid(),
		Home:       home,
		Web:        s.web,
		Items:      len(all),
		Repos:      len(repos),
		LooseEnds:  len(les),
		CanRestart: h.Restart != nil,
		Logs:       logs,
	})
}

func (s *Server) restart(w http.ResponseWriter, _ *http.Request) {
	s.cfgMu.RLock()
	fn := s.debug.Restart
	s.cfgMu.RUnlock()
	if fn == nil {
		reply(w, http.StatusNotImplemented, Error{Error: "restart is not supported by this server"})
		return
	}
	reply(w, http.StatusAccepted, map[string]bool{"restarting": true})
	fn()
}
