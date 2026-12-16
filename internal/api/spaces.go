package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/item"
)

// SpaceInfo is one space with how much of Herd uses it. Registered says
// the space is in the config's spaces list; an unregistered space is only
// named on items or project pins.
type SpaceInfo struct {
	Name       string `json:"name"`
	Items      int    `json:"items"`
	Projects   int    `json:"projects"`
	Registered bool   `json:"registered"`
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

// spaceConfig returns the config the space endpoints read: the one on disk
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

// cleanSpaceName trims a space name and rejects one that is empty or holds
// a comma, a line break or a slash, which would not survive a round trip
// through item files, the CLI or URLs.
func cleanSpaceName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		return "", errors.New("a space name is required")
	case strings.ContainsAny(name, ",\r\n/\\"):
		return "", fmt.Errorf("space name %q may not contain commas, line breaks or slashes", name)
	}
	return name, nil
}

// spacesOnItems returns every space named on an item.
func spacesOnItems(all []item.Item) map[string]bool {
	out := map[string]bool{}
	for _, it := range all {
		for _, sp := range it.Spaces {
			out[sp] = true
		}
	}
	return out
}

// spaceKnown reports whether a space exists anywhere: registered, pinned
// to a project, or named on an item.
func spaceKnown(cfg config.Config, onItems map[string]bool, name string) bool {
	if _, ok := cfg.Spaces[name]; ok || onItems[name] {
		return true
	}
	for _, sp := range cfg.ProjectSpaces {
		if sp == name {
			return true
		}
	}
	return false
}

// buildSpaces reports the space registry with usage counts. Spaces seen on
// items or project pins but not registered are listed too, so nothing is
// hidden.
func buildSpaces(cfg config.Config, all []item.Item) []SpaceInfo {
	byName := map[string]*SpaceInfo{}
	get := func(name string) *SpaceInfo {
		si, ok := byName[name]
		if !ok {
			si = &SpaceInfo{Name: name}
			byName[name] = si
		}
		return si
	}
	for name := range cfg.Spaces {
		get(name).Registered = true
	}
	for _, sp := range cfg.ProjectSpaces {
		get(sp).Projects++
	}
	for _, it := range all {
		for _, sp := range it.Spaces {
			get(sp).Items++
		}
	}
	out := make([]SpaceInfo, 0, len(byName))
	for _, si := range byName {
		out = append(out, *si)
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *Server) listSpaces(w http.ResponseWriter, r *http.Request) {
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, buildSpaces(s.spaceConfig(), all))
}

// createSpace registers a new space. It starts with no folders, so only
// explicit tags and project pins use it. A space already named on items
// may be registered; one already registered is a conflict.
func (s *Server) createSpace(w http.ResponseWriter, r *http.Request) {
	var req SpaceRequest
	if !decode(w, r, &req) {
		return
	}
	name, err := cleanSpaceName(req.Name)
	if err != nil {
		badRequest(w, err)
		return
	}
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	if _, err := s.mutateConfig(func(cfg *config.Config) error {
		if _, ok := cfg.Spaces[name]; ok {
			return conflictf("space %q already exists", name)
		}
		if cfg.Spaces == nil {
			cfg.Spaces = map[string][]string{}
		}
		cfg.Spaces[name] = []string{}
		return nil
	}); err != nil {
		failConfig(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// renameSpace renames a space in the config and on every item, project pin
// and quiet-hours rule that names it. The space need not be registered: one
// only named on items is renamed there.
func (s *Server) renameSpace(w http.ResponseWriter, r *http.Request) {
	var req RenameSpaceRequest
	if !decode(w, r, &req) {
		return
	}
	from := strings.TrimSpace(req.From)
	if from == "" {
		badRequest(w, errors.New("both names are required"))
		return
	}
	to, err := cleanSpaceName(req.To)
	if err != nil {
		badRequest(w, err)
		return
	}
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	onItems := spacesOnItems(all)
	if _, err := s.mutateConfig(func(cfg *config.Config) error {
		if !spaceKnown(*cfg, onItems, from) {
			return notFoundf("space %q does not exist", from)
		}
		if spaceKnown(*cfg, onItems, to) {
			return conflictf("space %q already exists", to)
		}
		if dirs, ok := cfg.Spaces[from]; ok {
			delete(cfg.Spaces, from)
			cfg.Spaces[to] = dirs
		}
		for p, sp := range cfg.ProjectSpaces {
			if sp == from {
				cfg.ProjectSpaces[p] = to
			}
		}
		if qh, ok := cfg.Nudges.SpaceQuietHours[from]; ok {
			delete(cfg.Nudges.SpaceQuietHours, from)
			cfg.Nudges.SpaceQuietHours[to] = qh
		}
		return nil
	}); err != nil {
		failConfig(w, err)
		return
	}
	n, err := s.rewriteSpaces(r.Context(), all, func(it item.Item) ([]string, bool) {
		if !slices.Contains(it.Spaces, from) {
			return nil, false
		}
		var next []string
		for _, sp := range it.Spaces {
			if sp == from {
				sp = to
			}
			if !slices.Contains(next, sp) {
				next = append(next, sp)
			}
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
// project pin and quiet-hours rule that names it. The space need not be
// registered.
func (s *Server) deleteSpace(w http.ResponseWriter, r *http.Request) {
	var req DeleteSpaceRequest
	if !decode(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		badRequest(w, errors.New("a space name is required"))
		return
	}
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	onItems := spacesOnItems(all)
	if _, err := s.mutateConfig(func(cfg *config.Config) error {
		if !spaceKnown(*cfg, onItems, name) {
			return notFoundf("space %q does not exist", name)
		}
		delete(cfg.Spaces, name)
		for p, sp := range cfg.ProjectSpaces {
			if sp == name {
				delete(cfg.ProjectSpaces, p)
			}
		}
		delete(cfg.Nudges.SpaceQuietHours, name)
		return nil
	}); err != nil {
		failConfig(w, err)
		return
	}
	n, err := s.rewriteSpaces(r.Context(), all, func(it item.Item) ([]string, bool) {
		if !slices.Contains(it.Spaces, name) {
			return nil, false
		}
		return slices.DeleteFunc(slices.Clone(it.Spaces), func(sp string) bool { return sp == name }), true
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
		badRequest(w, errors.New("path is required"))
		return
	}
	space := strings.TrimSpace(req.Space)
	if space != "" {
		var err error
		if space, err = cleanSpaceName(space); err != nil {
			badRequest(w, err)
			return
		}
	}
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	if _, err := s.mutateConfig(func(cfg *config.Config) error {
		for p := range cfg.ProjectSpaces {
			if normProjectPath(p) == path {
				delete(cfg.ProjectSpaces, p)
			}
		}
		if space == "" {
			return nil
		}
		if cfg.ProjectSpaces == nil {
			cfg.ProjectSpaces = map[string]string{}
		}
		if cfg.Spaces == nil {
			cfg.Spaces = map[string][]string{}
		}
		if _, ok := cfg.Spaces[space]; !ok {
			cfg.Spaces[space] = []string{}
		}
		cfg.ProjectSpaces[path] = space
		return nil
	}); err != nil {
		failConfig(w, err)
		return
	}
	if space == "" {
		reply(w, http.StatusOK, SpaceResult{})
		return
	}
	all, err := s.core.List(r.Context(), contract.Filter{})
	if err != nil {
		fail(w, err)
		return
	}
	n, err := s.rewriteSpaces(r.Context(), all, func(it item.Item) ([]string, bool) {
		if normProjectPath(it.Links["repo"]) != path || slices.Equal(it.Spaces, []string{space}) {
			return nil, false
		}
		return []string{space}, true
	})
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, SpaceResult{Items: n})
}

// errUnchanged tells rewriteSpaces an item needs no edit after all.
var errUnchanged = errors.New("unchanged")

// rewriteSpaces gives each candidate item the spaces transform returns for
// it, and reports how many items changed. Candidates are picked from all,
// then each is changed by its full id against its latest saved copy, so an
// edit made since the list was read is not lost.
func (s *Server) rewriteSpaces(ctx context.Context, all []item.Item, transform func(item.Item) ([]string, bool)) (int, error) {
	changed := 0
	for _, it := range all {
		if _, ok := transform(it); !ok {
			continue
		}
		_, err := s.core.Update(ctx, it.ID.String(), func(cur *item.Item) error {
			next, ok := transform(*cur)
			if !ok {
				return errUnchanged
			}
			cur.Spaces = next
			return nil
		})
		switch {
		case errors.Is(err, errUnchanged), errors.Is(err, contract.ErrNotFound):
			continue
		case err != nil:
			return changed, err
		}
		changed++
	}
	return changed, nil
}
