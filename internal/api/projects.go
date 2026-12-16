package api

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/display"
	"herd/internal/item"
	"herd/internal/state"
)

// Project is one repository known to Herd (discovered, explicitly watched,
// task-linked, pinned, or hidden).
type Project struct {
	Path       string    `json:"path"`
	Name       string    `json:"name"`
	Watched    bool      `json:"watched"`
	Pinned     bool      `json:"pinned"`
	Hidden     bool      `json:"hidden"`
	Discovered bool      `json:"discovered"`
	Explicit   bool      `json:"explicit"`
	Space      string    `json:"space,omitempty"`
	FirstSeen  time.Time `json:"first_seen,omitzero"`
	TaskCount  int       `json:"task_count"`
}

// ProjectRequest identifies a project folder to watch, unwatch, or unhide.
type ProjectRequest struct {
	Path string `json:"path"`
}

// PinProjectRequest pins or unpins a project folder.
type PinProjectRequest struct {
	Path   string `json:"path"`
	Pinned bool   `json:"pinned"`
}

func normProjectPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	return filepath.Clean(config.ExpandHome(s))
}

func (s *Server) projects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, _, _ := s.loadConfig()
	rs, err := s.core.Repos(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	all, err := s.core.List(ctx, contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, buildProjects(cfg, rs, all))
}

// buildProjects lists every repo Herd knows of: discovered, watched in the
// config, linked from items, pinned or hidden. Visible ones come first,
// pinned before the rest, then by name.
func buildProjects(cfg config.Config, rs []state.Repo, all []item.Item) []Project {
	byPath := map[string]*Project{}
	ensure := func(raw string) *Project {
		p := normProjectPath(raw)
		if p == "" {
			return nil
		}
		pr, ok := byPath[p]
		if !ok {
			pr = &Project{Path: p, Name: display.ProjectName(p)}
			byPath[p] = pr
		}
		return pr
	}

	for _, repo := range rs {
		if pr := ensure(repo.Path); pr != nil {
			pr.Discovered = true
			pr.FirstSeen = repo.FirstSeen
		}
	}
	for _, p := range cfg.Git.Repos {
		if pr := ensure(p); pr != nil {
			pr.Explicit = true
		}
	}
	for _, it := range all {
		if repo := it.Links["repo"]; repo != "" {
			if pr := ensure(repo); pr != nil {
				pr.TaskCount++
			}
		}
	}
	for _, p := range cfg.Git.Pinned {
		if pr := ensure(p); pr != nil {
			pr.Pinned = true
		}
	}
	for _, p := range cfg.Git.Hidden {
		if pr := ensure(p); pr != nil {
			pr.Hidden = true
		}
	}

	out := make([]Project, 0, len(byPath))
	for _, pr := range byPath {
		pr.Space = cfg.ProjectSpace(pr.Path)
		if cfg.Git.IsHidden(pr.Path) {
			pr.Hidden = true
			pr.Watched = false
			pr.Pinned = false
		} else {
			pr.Watched = pr.Explicit || (cfg.Modules.Discovery && pr.Discovered) || pr.TaskCount > 0
			pr.Pinned = cfg.Git.IsPinned(pr.Path)
		}
		out = append(out, *pr)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Hidden != out[j].Hidden {
			return !out[i].Hidden
		}
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].Watched != out[j].Watched {
			return out[i].Watched
		}
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Path < out[j].Path
	})

	return out
}

// errConfigUnavailable means this server has no editable config home.
var errConfigUnavailable = errors.New("config editing is unavailable for this server")

// statusError is an error that carries the HTTP status to answer with.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

func conflictf(format string, a ...any) error {
	return &statusError{code: http.StatusConflict, msg: fmt.Sprintf(format, a...)}
}

func notFoundf(format string, a ...any) error {
	return &statusError{code: http.StatusNotFound, msg: fmt.Sprintf(format, a...)}
}

// mutateConfig loads the config from disk, applies mutate, saves it and
// hot-applies the result, all under one write lock so concurrent edits
// can't save over each other. When mutate returns an error nothing is
// saved. It returns errConfigUnavailable when the server has no config
// home to edit.
func (s *Server) mutateConfig(mutate func(cfg *config.Config) error) (config.Config, error) {
	s.cfgWriteMu.Lock()
	defer s.cfgWriteMu.Unlock()
	s.cfgMu.RLock()
	home, hasCfg, prev := s.home, s.hasCfg, s.cfg
	s.cfgMu.RUnlock()

	if !hasCfg || home == "" {
		return prev, errConfigUnavailable
	}

	cfg, err := config.LoadUnexpanded(home)
	if err != nil {
		cfg = cloneConfig(prev)
	}
	if err := mutate(&cfg); err != nil {
		return cfg, err
	}
	if err := config.Save(home, cfg); err != nil {
		return cfg, err
	}
	s.applyConfig(cfg)
	return cfg, nil
}

// applyConfig makes a freshly saved config the running one: the server's
// copy, Core's live settings and anyone listening for config changes.
// Call it with cfgWriteMu held.
func (s *Server) applyConfig(cfg config.Config) {
	s.cfgMu.Lock()
	s.cfg = cfg
	listen := s.onConfig
	s.cfgMu.Unlock()
	s.core.ApplyConfig(runtimeFromConfig(cfg))
	if listen != nil {
		listen(cloneConfig(cfg))
	}
}

// cloneConfig deep-copies a config through YAML, so a copy can be changed
// without touching maps and slices the original shares.
func cloneConfig(cfg config.Config) config.Config {
	raw, err := config.MarshalYAML(cfg)
	if err != nil {
		return cfg
	}
	out, err := config.ParseYAML(raw)
	if err != nil {
		return cfg
	}
	return out
}

// failConfig turns a mutateConfig error into a reply: forbidden when the
// server has no config home, the error's own status when it has one, and
// a bad request otherwise.
func failConfig(w http.ResponseWriter, err error) {
	var se *statusError
	switch {
	case errors.Is(err, errConfigUnavailable):
		reply(w, http.StatusForbidden, Error{Error: err.Error()})
	case errors.As(err, &se):
		reply(w, se.code, Error{Error: se.msg})
	default:
		badRequest(w, err)
	}
}

func (s *Server) mutateProjectConfig(w http.ResponseWriter, mutate func(cfg *config.Config)) {
	if _, err := s.mutateConfig(func(cfg *config.Config) error { mutate(cfg); return nil }); err != nil {
		failConfig(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func addPathUnique(list []string, raw string) []string {
	target := normProjectPath(raw)
	for _, existing := range list {
		if normProjectPath(existing) == target {
			return list
		}
	}
	return append(list, strings.TrimSpace(raw))
}

func removePath(list []string, raw string) []string {
	target := normProjectPath(raw)
	var out []string
	for _, existing := range list {
		if normProjectPath(existing) != target {
			out = append(out, existing)
		}
	}
	return out
}

func (s *Server) watchProject(w http.ResponseWriter, r *http.Request) {
	var req ProjectRequest
	if !decode(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Path)
	if p == "" {
		badRequest(w, fmt.Errorf("path is required"))
		return
	}
	s.mutateProjectConfig(w, func(cfg *config.Config) {
		cfg.Git.Hidden = removePath(cfg.Git.Hidden, p)
		cfg.Git.Repos = addPathUnique(cfg.Git.Repos, p)
	})
}

func (s *Server) unwatchProject(w http.ResponseWriter, r *http.Request) {
	var req ProjectRequest
	if !decode(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Path)
	if p == "" {
		badRequest(w, fmt.Errorf("path is required"))
		return
	}
	s.mutateProjectConfig(w, func(cfg *config.Config) {
		cfg.Git.Repos = removePath(cfg.Git.Repos, p)
		cfg.Git.Pinned = removePath(cfg.Git.Pinned, p)
		cfg.Git.Hidden = addPathUnique(cfg.Git.Hidden, p)
	})
}

func (s *Server) unhideProject(w http.ResponseWriter, r *http.Request) {
	var req ProjectRequest
	if !decode(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Path)
	if p == "" {
		badRequest(w, fmt.Errorf("path is required"))
		return
	}
	s.mutateProjectConfig(w, func(cfg *config.Config) {
		cfg.Git.Hidden = removePath(cfg.Git.Hidden, p)
	})
}

func (s *Server) pinProject(w http.ResponseWriter, r *http.Request) {
	var req PinProjectRequest
	if !decode(w, r, &req) {
		return
	}
	p := strings.TrimSpace(req.Path)
	if p == "" {
		badRequest(w, fmt.Errorf("path is required"))
		return
	}
	s.mutateProjectConfig(w, func(cfg *config.Config) {
		if req.Pinned {
			cfg.Git.Hidden = removePath(cfg.Git.Hidden, p)
			cfg.Git.Pinned = addPathUnique(cfg.Git.Pinned, p)
		} else {
			cfg.Git.Pinned = removePath(cfg.Git.Pinned, p)
		}
	})
}
