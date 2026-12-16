package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/core"
)

// SpaceInfo is one space with how much of Herd uses it.
type SpaceInfo struct {
	Name     string `json:"name"`
	Items    int    `json:"items"`
	Projects int    `json:"projects"`
}

// SpaceRequest names a space to register.
type SpaceRequest struct {
	Name string `json:"name"`
}

// RenameSpaceRequest renames a space from From to To.
type RenameSpaceRequest struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DeleteSpaceRequest names a space to remove.
type DeleteSpaceRequest struct {
	Name string `json:"name"`
}

// ProjectSpaceRequest moves a project to a space. An empty Space clears the
// project's pin; other items keep their tags.
type ProjectSpaceRequest struct {
	Path  string `json:"path"`
	Space string `json:"space"`
}

// SpaceResult reports how many items a space change touched.
type SpaceResult struct {
	Items int `json:"items"`
}

// spaceConfig returns the config the space endpoints edit: the one on disk
// when there is a home, otherwise the running config.
func (s *Server) spaceConfig() config.Config {
	cfg := s.CurrentConfig()
	if s.home != "" {
		if disk, err := config.LoadUnexpanded(s.home); err == nil {
			cfg = disk
		}
	}
	return cfg
}

// listSpaces reports the space registry with usage counts. Spaces seen on
// items but not yet registered are listed too, so nothing is hidden.
func (s *Server) listSpaces(w http.ResponseWriter, r *http.Request) {
	cfg := s.spaceConfig()
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	items := map[string]int{}
	names := map[string]bool{}
	for name := range cfg.Spaces {
		names[name] = true
	}
	for _, it := range all {
		for _, sp := range it.Spaces {
			names[sp] = true
			items[sp]++
		}
	}
	out := make([]SpaceInfo, 0, len(names))
	for name := range names {
		projects := 0
		for _, sp := range cfg.ProjectSpaces {
			if sp == name {
				projects++
			}
		}
		out = append(out, SpaceInfo{Name: name, Items: items[name], Projects: projects})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	reply(w, http.StatusOK, out)
}

// createSpace registers a new space. It starts with no folders, so only
// explicit tags and project pins use it.
func (s *Server) createSpace(w http.ResponseWriter, r *http.Request) {
	var req SpaceRequest
	if !decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		badRequest(w, fmt.Errorf("name is required"))
		return
	}
	if _, ok := s.spaceConfig().Spaces[name]; ok {
		badRequest(w, fmt.Errorf("space %q already exists", name))
		return
	}
	if _, err := s.mutateConfig(func(cfg *config.Config) {
		if cfg.Spaces == nil {
			cfg.Spaces = map[string][]string{}
		}
		cfg.Spaces[name] = []string{}
	}); err != nil {
		failConfig(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// renameSpace renames a space in the config and on every item, project pin
// and quiet-hours rule that names it.
func (s *Server) renameSpace(w http.ResponseWriter, r *http.Request) {
	var req RenameSpaceRequest
	if !decode(w, r, &req) {
		return
	}
	from, to := strings.TrimSpace(req.From), strings.TrimSpace(req.To)
	if from == "" || to == "" {
		badRequest(w, fmt.Errorf("both names are required"))
		return
	}
	cfg := s.spaceConfig()
	if _, ok := cfg.Spaces[from]; !ok {
		badRequest(w, fmt.Errorf("space %q does not exist", from))
		return
	}
	if _, ok := cfg.Spaces[to]; ok {
		badRequest(w, fmt.Errorf("space %q already exists", to))
		return
	}
	if _, err := s.mutateConfig(func(cfg *config.Config) {
		dirs := cfg.Spaces[from]
		if cfg.Spaces == nil {
			cfg.Spaces = map[string][]string{}
		}
		delete(cfg.Spaces, from)
		cfg.Spaces[to] = dirs
		for p, sp := range cfg.ProjectSpaces {
			if sp == from {
				cfg.ProjectSpaces[p] = to
			}
		}
		if qh, ok := cfg.Nudges.SpaceQuietHours[from]; ok {
			delete(cfg.Nudges.SpaceQuietHours, from)
			cfg.Nudges.SpaceQuietHours[to] = qh
		}
	}); err != nil {
		failConfig(w, err)
		return
	}
	n, err := s.rewriteSpaces(r.Context(), func(spaces []string) ([]string, bool) {
		var next []string
		for _, sp := range spaces {
			if sp == from {
				if !slices.Contains(next, to) {
					next = append(next, to)
				}
				continue
			}
			next = append(next, sp)
		}
		if slices.Equal(spaces, next) {
			return spaces, false
		}
		return next, true
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, SpaceResult{Items: n})
}

// deleteSpace removes a space from the config and strips it from every item,
// project pin and quiet-hours rule that names it.
func (s *Server) deleteSpace(w http.ResponseWriter, r *http.Request) {
	var req DeleteSpaceRequest
	if !decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		badRequest(w, fmt.Errorf("name is required"))
		return
	}
	if _, ok := s.spaceConfig().Spaces[name]; !ok {
		badRequest(w, fmt.Errorf("space %q does not exist", name))
		return
	}
	if _, err := s.mutateConfig(func(cfg *config.Config) {
		delete(cfg.Spaces, name)
		for p, sp := range cfg.ProjectSpaces {
			if sp == name {
				delete(cfg.ProjectSpaces, p)
			}
		}
		delete(cfg.Nudges.SpaceQuietHours, name)
	}); err != nil {
		failConfig(w, err)
		return
	}
	n, err := s.rewriteSpaces(r.Context(), func(spaces []string) ([]string, bool) {
		var next []string
		for _, sp := range spaces {
			if sp != name {
				next = append(next, sp)
			}
		}
		if slices.Equal(spaces, next) {
			return spaces, false
		}
		return next, true
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, SpaceResult{Items: n})
}

// setProjectSpace pins a project to one space, replacing any earlier pin.
// Every item linked to the project gets exactly that space. An empty space
// clears the pin and leaves item tags alone.
func (s *Server) setProjectSpace(w http.ResponseWriter, r *http.Request) {
	var req ProjectSpaceRequest
	if !decode(w, r, &req) {
		return
	}
	path := normProjectPath(req.Path)
	if path == "" {
		badRequest(w, fmt.Errorf("path is required"))
		return
	}
	space := strings.TrimSpace(req.Space)
	if _, err := s.mutateConfig(func(cfg *config.Config) {
		if cfg.ProjectSpaces == nil {
			cfg.ProjectSpaces = map[string]string{}
		}
		if space == "" {
			for p := range cfg.ProjectSpaces {
				if normProjectPath(p) == path {
					delete(cfg.ProjectSpaces, p)
				}
			}
			return
		}
		if cfg.Spaces == nil {
			cfg.Spaces = map[string][]string{}
		}
		if _, ok := cfg.Spaces[space]; !ok {
			cfg.Spaces[space] = []string{}
		}
		cfg.ProjectSpaces[path] = space
	}); err != nil {
		failConfig(w, err)
		return
	}
	if space == "" {
		reply(w, http.StatusOK, SpaceResult{})
		return
	}
	n, err := s.rewriteProjectSpaces(r.Context(), path, space)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, SpaceResult{Items: n})
}

// rewriteSpaces applies transform to every item's space list and edits the
// items it changes. It reports how many items changed.
func (s *Server) rewriteSpaces(ctx context.Context, transform func(spaces []string) ([]string, bool)) (int, error) {
	all, err := s.core.List(ctx, contract.Filter{})
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, it := range all {
		next, ok := transform(it.Spaces)
		if !ok {
			continue
		}
		spaces := next
		if _, err := s.core.Edit(ctx, it.ShortID(), core.EditRequest{Spaces: &spaces}); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// rewriteProjectSpaces replaces the spaces of every item linked to the
// project at path with the single space, and reports how many changed.
func (s *Server) rewriteProjectSpaces(ctx context.Context, path, space string) (int, error) {
	all, err := s.core.List(ctx, contract.Filter{})
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, it := range all {
		if normProjectPath(it.Links["repo"]) != path {
			continue
		}
		next := []string{space}
		if slices.Equal(it.Spaces, next) {
			continue
		}
		spaces := next
		if _, err := s.core.Edit(ctx, it.ShortID(), core.EditRequest{Spaces: &spaces}); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
