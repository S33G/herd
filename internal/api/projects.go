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
	FirstSeen  time.Time `json:"first_seen,omitempty"`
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
	cfg := s.CurrentConfig()
	if s.home != "" {
		if disk, err := config.LoadUnexpanded(s.home); err == nil {
			cfg = disk
		}
	}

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

	if rs, err := s.core.Repos(ctx); err == nil {
		for _, repo := range rs {
			if pr := ensure(repo.Path); pr != nil {
				pr.Discovered = true
				pr.FirstSeen = repo.FirstSeen
			}
		}
	}
	for _, p := range cfg.Git.Repos {
		if pr := ensure(p); pr != nil {
			pr.Explicit = true
		}
	}
	if all, err := s.core.List(ctx, contract.Filter{}); err == nil {
		for _, it := range all {
			if repo := it.Links["repo"]; repo != "" {
				if pr := ensure(repo); pr != nil {
					pr.TaskCount++
				}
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

	reply(w, http.StatusOK, out)
}

// errConfigUnavailable means this server has no editable config home.
var errConfigUnavailable = errors.New("config editing is unavailable for this server")

// mutateConfig loads the config from disk, applies mutate, saves it and
// hot-applies the result. It returns errConfigUnavailable when the server
// has no config home to edit.
func (s *Server) mutateConfig(mutate func(cfg *config.Config)) (config.Config, error) {
	s.cfgMu.Lock()
	home, hasCfg, prev := s.home, s.hasCfg, s.cfg
	s.cfgMu.Unlock()

	if !hasCfg || home == "" {
		return prev, errConfigUnavailable
	}

	cfg, err := config.LoadUnexpanded(home)
	if err != nil {
		cfg = prev
	}
	mutate(&cfg)
	if err := config.Save(home, cfg); err != nil {
		return cfg, err
	}
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
	s.core.ApplyConfig(runtimeFromConfig(cfg))
	return cfg, nil
}

// failConfig turns a mutateConfig error into a reply: forbidden when the
// server has no config home, a bad request otherwise.
func failConfig(w http.ResponseWriter, err error) {
	if errors.Is(err, errConfigUnavailable) {
		reply(w, http.StatusForbidden, Error{Error: err.Error()})
		return
	}
	badRequest(w, err)
}

func (s *Server) mutateProjectConfig(w http.ResponseWriter, mutate func(cfg *config.Config)) {
	if _, err := s.mutateConfig(mutate); err != nil {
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
