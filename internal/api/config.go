package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"herd/internal/config"
	"herd/internal/core"
	"herd/internal/item"
	"herd/internal/nudge"
)

// ConfigResponse is returned by GET /v1/config and PUT /v1/config.
type ConfigResponse struct {
	Path            string     `json:"path,omitempty"`
	Editable        bool       `json:"editable"`
	RestartRequired bool       `json:"restart_required,omitempty"`
	Config          ConfigView `json:"config"`
	YAML            string     `json:"yaml,omitempty"`
}

// UpdateConfigRequest updates machine configuration either via structured
// fields (Config) or raw YAML text (YAML).
type UpdateConfigRequest struct {
	Config *ConfigView `json:"config,omitempty"`
	YAML   *string     `json:"yaml,omitempty"`
}

// ConfigView is the JSON shape of ~/.herd/config.yaml used by the API and UI.
type ConfigView struct {
	Modules ModulesView         `json:"modules"`
	Notes   NotesView           `json:"notes"`
	Board   BoardConfigView     `json:"board"`
	Nudges  NudgesView          `json:"nudges"`
	Scan    ScanView            `json:"scan"`
	Git     GitConfigView       `json:"git"`
	Saves   FileSaveView        `json:"file_save"`
	Web     WebConfigView       `json:"web"`
	Metrics ListenView          `json:"metrics"`
	Mesh    MeshConfigView      `json:"mesh"`
	LLM     LLMView             `json:"llm"`
	Handoff HandoffConfigView   `json:"handoff"`
	Sources SourcesView         `json:"sources"`
	Spaces  map[string][]string `json:"spaces,omitempty"`
	// ProjectSpaces pins a project (repo path) to one space.
	ProjectSpaces map[string]string `json:"project_spaces,omitempty"`
}

// ModulesView holds all optional module switches.
type ModulesView struct {
	AutoRecord     bool `json:"auto_record"`
	Discovery      bool `json:"discovery"`
	FileSave       bool `json:"file_save"`
	LooseEnds      bool `json:"worktrees_and_stashes"`
	Timebox        bool `json:"timebox"`
	QuickCapture   bool `json:"quick_capture"`
	SessionResume  bool `json:"session_resume"`
	Churn          bool `json:"churn"`
	TokenSpend     bool `json:"token_spend"`
	LocalLLM       bool `json:"local_llm"`
	Handoff        bool `json:"handoff"`
	MCP            bool `json:"mcp"`
	Divergence     bool `json:"divergence"`
	DuplicateRepos bool `json:"duplicate_repos"`
}

// NotesView holds display toggles for notes.
type NotesView struct {
	Show         bool `json:"show"`
	Nest         bool `json:"nest"`
	FreeFloating bool `json:"free_floating"`
	FromTools    bool `json:"from_tools"`
}

// BoardConfigView configures board timeouts and activity sources.
type BoardConfigView struct {
	DoingTimeout   string          `json:"doing_timeout"`
	ColdNudgeAfter string          `json:"cold_nudge_after"`
	Activity       map[string]bool `json:"activity,omitempty"`
}

// NudgesView configures digest time and quiet hours.
type NudgesView struct {
	DigestTime      string            `json:"digest_time"`
	QuietHours      string            `json:"quiet_hours"`
	SpaceQuietHours map[string]string `json:"space_quiet_hours,omitempty"`
}

// ScanView configures repository discovery.
type ScanView struct {
	Paths    []string `json:"paths,omitempty"`
	Ignore   []string `json:"ignore,omitempty"`
	Depth    int      `json:"depth"`
	Interval string   `json:"interval"`
}

// GitConfigView configures how Herd watches repositories.
type GitConfigView struct {
	Fetch     bool             `json:"fetch"`
	Repos     []string         `json:"repos,omitempty"`
	Pinned    []string         `json:"pinned,omitempty"`
	Hidden    []string         `json:"hidden,omitempty"`
	LooseEnds LooseEndAgesView `json:"loose_ends"`
}

// LooseEndAgesView holds thresholds for loose-end detection.
type LooseEndAgesView struct {
	WorktreeAfter string `json:"worktree_after"`
	StashAfter    string `json:"stash_after"`
	UnpushedAfter string `json:"unpushed_after"`
}

// FileSaveView configures file-save watching.
type FileSaveView struct {
	Paths    []string `json:"paths,omitempty"`
	Ignore   []string `json:"ignore,omitempty"`
	Debounce string   `json:"debounce"`
}

// WebConfigView configures the local web UI.
type WebConfigView struct {
	Enabled bool     `json:"enabled"`
	Addr    string   `json:"addr"`
	Hosts   []string `json:"hosts,omitempty"`
}

// ListenView configures an optional network listener.
type ListenView struct {
	Enabled bool   `json:"enabled"`
	Addr    string `json:"addr"`
}

// MeshConfigView configures multi-machine mesh sync.
type MeshConfigView struct {
	Enabled   bool   `json:"enabled"`
	Name      string `json:"name"`
	Listen    string `json:"listen"`
	Transport string `json:"transport"`
	Interval  string `json:"interval"`
}

// LLMView configures the optional local model server. APIKey and ClearAPIKey
// are write-only on PUT /v1/config and are never returned by GET /v1/config.
type LLMView struct {
	URL          string `json:"url"`
	Model        string `json:"model"`
	APIKeyEnv    string `json:"api_key_env,omitempty"`
	APIKeySet    bool   `json:"api_key_set,omitempty"`
	APIKeySource string `json:"api_key_source,omitempty"`
	APIKey       string `json:"api_key,omitempty"`
	ClearAPIKey  bool   `json:"clear_api_key,omitempty"`
}

// HandoffConfigView configures Send to tool defaults.
type HandoffConfigView struct {
	Dir string `json:"dir"`
}

// SourcesView configures optional Git host and AI tool connectors.
type SourcesView struct {
	GitLab     HostSourceView `json:"gitlab"`
	GitHub     HostSourceView `json:"github"`
	ClaudeCode ToolSourceView `json:"claude_code"`
	Codex      ToolSourceView `json:"codex"`
	Cursor     ToolSourceView `json:"cursor"`
}

// HostSourceView configures a Git host API source.
type HostSourceView struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	TokenEnv string `json:"token_env"`
	Interval string `json:"interval"`
}

// ToolSourceView configures an AI tool connector.
type ToolSourceView struct {
	Enabled bool   `json:"enabled"`
	Dir     string `json:"dir"`
}

// SetConfig binds the API server to a machine config file under home so
// GET/PUT /v1/config can read and save ~/.herd/config.yaml. Call before serving.
func (s *Server) SetConfig(home string, cfg config.Config) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.home = home
	s.cfg = cfg
	s.hasCfg = true
}

// OnConfigApplied registers f to be called with each config saved through
// the API, after it is applied to Core. The daemon uses it to keep settings
// Core doesn't hold, such as space inheritance, live. Call before serving.
func (s *Server) OnConfigApplied(f func(config.Config)) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.onConfig = f
}

// CurrentConfig returns the most recently saved machine configuration.
func (s *Server) CurrentConfig() config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if !s.hasCfg {
		return config.Default()
	}
	return s.cfg
}

// loadConfig returns the machine config as the API shows it: the file on
// disk when the server has a config home (falling back to the last saved
// copy if the file won't read), or the defaults with Core's live module
// switches when it hasn't. Editable says whether it can be changed.
func (s *Server) loadConfig() (cfg config.Config, home string, editable bool) {
	s.cfgMu.RLock()
	home, hasCfg, cached := s.home, s.hasCfg, s.cfg
	s.cfgMu.RUnlock()

	if !hasCfg || home == "" {
		cfg := config.Default()
		rc := s.core.RuntimeConfig()
		cfg.Modules.QuickCapture = rc.QuickCapture
		cfg.Modules.Timebox = rc.Timebox
		cfg.Modules.FileSave = rc.FileSave
		cfg.Modules.SessionResume = rc.SessionResume
		cfg.Modules.AutoRecord = rc.AutoRecord
		cfg.Modules.Handoff = rc.Handoff
		cfg.Modules.MCP = rc.MCP
		cfg.Modules.Churn = rc.Churn
		cfg.Modules.TokenSpend = rc.TokenSpend
		cfg.Modules.Divergence = rc.Divergence
		cfg.Modules.DuplicateRepos = rc.Duplicates
		if rc.DoingTimeout > 0 {
			cfg.Board.DoingTimeout = item.Duration(rc.DoingTimeout)
		}
		return cfg, "", false
	}
	cfg, err := config.LoadUnexpanded(home)
	if err != nil {
		cfg = cached
	}
	return cfg, home, true
}

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	cfg, home, editable := s.loadConfig()
	if !editable {
		reply(w, http.StatusOK, ConfigResponse{
			Editable: false,
			Config:   toConfigView("", cfg),
		})
		return
	}
	raw, _ := config.MarshalYAML(cfg)
	reply(w, http.StatusOK, ConfigResponse{
		Path:     filepath.Join(home, "config.yaml"),
		Editable: true,
		Config:   toConfigView(home, cfg),
		YAML:     raw,
	})
}

func (s *Server) updateConfig(w http.ResponseWriter, r *http.Request) {
	s.cfgWriteMu.Lock()
	defer s.cfgWriteMu.Unlock()
	s.cfgMu.RLock()
	home, hasCfg, prev := s.home, s.hasCfg, s.cfg
	s.cfgMu.RUnlock()

	if !hasCfg || home == "" {
		reply(w, http.StatusForbidden, Error{Error: "config editing is unavailable for this server"})
		return
	}

	var req UpdateConfigRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Config == nil && req.YAML == nil {
		badRequest(w, fmt.Errorf("provide config or yaml"))
		return
	}

	base, err := config.LoadUnexpanded(home)
	if err != nil {
		base = cloneConfig(prev)
	}

	var next config.Config
	keyChanged := false
	if req.YAML != nil {
		next, err = config.ParseYAML(*req.YAML)
		if err != nil {
			badRequest(w, err)
			return
		}
	} else {
		next, err = applyConfigView(base, *req.Config)
		if err != nil {
			badRequest(w, err)
			return
		}
		if req.Config.LLM.ClearAPIKey {
			if err := config.DeleteLLMAPIKey(home); err != nil {
				badRequest(w, err)
				return
			}
			keyChanged = true
		} else if k := strings.TrimSpace(req.Config.LLM.APIKey); k != "" {
			if err := config.SaveLLMAPIKey(home, k); err != nil {
				badRequest(w, err)
				return
			}
			keyChanged = true
		}
	}

	if err := config.Save(home, next); err != nil {
		badRequest(w, err)
		return
	}

	restart := keyChanged || needsDaemonRestart(base, next)

	// Hot-apply live runtime settings to Core immediately.
	s.applyConfig(next)

	raw, _ := config.MarshalYAML(next)
	reply(w, http.StatusOK, ConfigResponse{
		Path:            filepath.Join(home, "config.yaml"),
		Editable:        true,
		RestartRequired: restart,
		Config:          toConfigView(home, next),
		YAML:            raw,
	})
}

func runtimeFromConfig(cfg config.Config) core.RuntimeConfig {
	return core.RuntimeConfig{
		QuickCapture:  cfg.Modules.QuickCapture,
		Timebox:       cfg.Modules.Timebox,
		FileSave:      cfg.Modules.FileSave,
		SessionResume: cfg.Modules.SessionResume,
		AutoRecord:    cfg.Modules.AutoRecord,
		Handoff:       cfg.Modules.Handoff,
		MCP:           cfg.Modules.MCP,
		Churn:         cfg.Modules.Churn,
		TokenSpend:    cfg.Modules.TokenSpend,
		Divergence:    cfg.Modules.Divergence,
		Duplicates:    cfg.Modules.DuplicateRepos,
		DoingTimeout:  time.Duration(cfg.Board.DoingTimeout),
		Nudges: nudge.Rules{
			ColdAfter:       time.Duration(cfg.Board.ColdNudgeAfter),
			QuietHours:      cfg.Nudges.QuietHours,
			SpaceQuietHours: cfg.Nudges.SpaceQuietHours,
		},
		HandoffDir: config.ExpandHome(cfg.Handoff.Dir),
	}
}

func needsDaemonRestart(oldCfg, newCfg config.Config) bool {
	// Pinned projects are pure UI ordering and never need a daemon restart.
	oldGit, newGit := oldCfg.Git, newCfg.Git
	oldGit.Pinned, newGit.Pinned = nil, nil
	// Spaces and project pins apply live: the daemon's space inheritance
	// follows OnConfigApplied.
	return oldCfg.Modules.Discovery != newCfg.Modules.Discovery ||
		oldCfg.Modules.FileSave != newCfg.Modules.FileSave ||
		oldCfg.Modules.LooseEnds != newCfg.Modules.LooseEnds ||
		oldCfg.Modules.LocalLLM != newCfg.Modules.LocalLLM ||
		!sameSetting(oldCfg.Scan, newCfg.Scan) ||
		!sameSetting(oldGit, newGit) ||
		!sameSetting(oldCfg.Saves, newCfg.Saves) ||
		!sameSetting(oldCfg.Web, newCfg.Web) ||
		!sameSetting(oldCfg.Metrics, newCfg.Metrics) ||
		!sameSetting(oldCfg.Mesh, newCfg.Mesh) ||
		!sameSetting(oldCfg.LLM, newCfg.LLM) ||
		!sameSetting(oldCfg.Sources, newCfg.Sources)
}

// sameSetting compares two config sections as they would be written, so
// an empty list and a missing one count as the same.
func sameSetting(a, b any) bool {
	ya, errA := yaml.Marshal(a)
	yb, errB := yaml.Marshal(b)
	if errA != nil || errB != nil {
		return reflect.DeepEqual(a, b)
	}
	return string(ya) == string(yb)
}

func formatOptDuration(d item.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.String()
}

func parseOptDuration(field, raw string) (item.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" || s == "0s" {
		return 0, nil
	}
	d, err := item.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", field, err)
	}
	return d, nil
}

func toConfigView(home string, c config.Config) ConfigView {
	_, keySource := config.ResolveLLMAPIKey(home, c.LLM, os.Getenv)
	return ConfigView{
		Modules: modulesView(c),
		Notes:   notesView(c),
		Board: BoardConfigView{
			DoingTimeout:   formatOptDuration(c.Board.DoingTimeout),
			ColdNudgeAfter: formatOptDuration(c.Board.ColdNudgeAfter),
			Activity:       c.Board.Activity,
		},
		Nudges: NudgesView{
			DigestTime:      c.Nudges.DigestTime,
			QuietHours:      c.Nudges.QuietHours,
			SpaceQuietHours: c.Nudges.SpaceQuietHours,
		},
		Scan: ScanView{
			Paths:    c.Scan.Paths,
			Ignore:   c.Scan.Ignore,
			Depth:    c.Scan.Depth,
			Interval: formatOptDuration(c.Scan.Interval),
		},
		Git: GitConfigView{
			Fetch:  c.Git.Fetch,
			Repos:  c.Git.Repos,
			Pinned: c.Git.Pinned,
			Hidden: c.Git.Hidden,
			LooseEnds: LooseEndAgesView{
				WorktreeAfter: formatOptDuration(c.Git.LooseEnds.WorktreeAfter),
				StashAfter:    formatOptDuration(c.Git.LooseEnds.StashAfter),
				UnpushedAfter: formatOptDuration(c.Git.LooseEnds.UnpushedAfter),
			},
		},
		Saves: FileSaveView{
			Paths:    c.Saves.Paths,
			Ignore:   c.Saves.Ignore,
			Debounce: formatOptDuration(c.Saves.Debounce),
		},
		Web: WebConfigView{
			Enabled: c.Web.Enabled,
			Addr:    c.Web.Addr,
			Hosts:   c.Web.Hosts,
		},
		Metrics: ListenView{
			Enabled: c.Metrics.Enabled,
			Addr:    c.Metrics.Addr,
		},
		Mesh: MeshConfigView{
			Enabled:   c.Mesh.Enabled,
			Name:      c.Mesh.Name,
			Listen:    c.Mesh.Listen,
			Transport: c.Mesh.Transport,
			Interval:  formatOptDuration(c.Mesh.Interval),
		},
		LLM: LLMView{
			URL:          c.LLM.URL,
			Model:        c.LLM.Model,
			APIKeyEnv:    c.LLM.APIKeyEnv,
			APIKeySet:    keySource != "",
			APIKeySource: keySource,
		},
		Handoff: HandoffConfigView{
			Dir: c.Handoff.Dir,
		},
		Sources: SourcesView{
			GitLab: HostSourceView{
				Enabled:  c.Sources.GitLab.Enabled,
				URL:      c.Sources.GitLab.URL,
				TokenEnv: c.Sources.GitLab.TokenEnv,
				Interval: formatOptDuration(c.Sources.GitLab.Interval),
			},
			GitHub: HostSourceView{
				Enabled:  c.Sources.GitHub.Enabled,
				URL:      c.Sources.GitHub.URL,
				TokenEnv: c.Sources.GitHub.TokenEnv,
				Interval: formatOptDuration(c.Sources.GitHub.Interval),
			},
			ClaudeCode: ToolSourceView{Enabled: c.Sources.ClaudeCode.Enabled, Dir: c.Sources.ClaudeCode.Dir},
			Codex:      ToolSourceView{Enabled: c.Sources.Codex.Enabled, Dir: c.Sources.Codex.Dir},
			Cursor:     ToolSourceView{Enabled: c.Sources.Cursor.Enabled, Dir: c.Sources.Cursor.Dir},
		},
		Spaces:        c.Spaces,
		ProjectSpaces: c.ProjectSpaces,
	}
}

// modulesView is the module switches as the API sends them.
func modulesView(c config.Config) ModulesView {
	return ModulesView{
		AutoRecord:     c.Modules.AutoRecord,
		Discovery:      c.Modules.Discovery,
		FileSave:       c.Modules.FileSave,
		LooseEnds:      c.Modules.LooseEnds,
		Timebox:        c.Modules.Timebox,
		QuickCapture:   c.Modules.QuickCapture,
		SessionResume:  c.Modules.SessionResume,
		Churn:          c.Modules.Churn,
		TokenSpend:     c.Modules.TokenSpend,
		LocalLLM:       c.Modules.LocalLLM,
		Handoff:        c.Modules.Handoff,
		MCP:            c.Modules.MCP,
		Divergence:     c.Modules.Divergence,
		DuplicateRepos: c.Modules.DuplicateRepos,
	}
}

// notesView is the note display switches as the API sends them.
func notesView(c config.Config) NotesView {
	return NotesView{
		Show:         c.Notes.Show,
		Nest:         c.Notes.Nest,
		FreeFloating: c.Notes.FreeFloating,
		FromTools:    c.Notes.FromTools,
	}
}

func applyConfigView(base config.Config, v ConfigView) (config.Config, error) {
	c := base
	c.Modules = config.Modules{
		AutoRecord:     v.Modules.AutoRecord,
		Discovery:      v.Modules.Discovery,
		FileSave:       v.Modules.FileSave,
		LooseEnds:      v.Modules.LooseEnds,
		Timebox:        v.Modules.Timebox,
		QuickCapture:   v.Modules.QuickCapture,
		SessionResume:  v.Modules.SessionResume,
		Churn:          v.Modules.Churn,
		TokenSpend:     v.Modules.TokenSpend,
		LocalLLM:       v.Modules.LocalLLM,
		Handoff:        v.Modules.Handoff,
		MCP:            v.Modules.MCP,
		Divergence:     v.Modules.Divergence,
		DuplicateRepos: v.Modules.DuplicateRepos,
	}
	c.Notes = config.Notes{
		Show:         v.Notes.Show,
		Nest:         v.Notes.Nest,
		FreeFloating: v.Notes.FreeFloating,
		FromTools:    v.Notes.FromTools,
	}
	var err error
	if c.Board.DoingTimeout, err = parseOptDuration("board.doing_timeout", v.Board.DoingTimeout); err != nil {
		return c, err
	}
	if c.Board.ColdNudgeAfter, err = parseOptDuration("board.cold_nudge_after", v.Board.ColdNudgeAfter); err != nil {
		return c, err
	}
	if v.Board.Activity != nil {
		c.Board.Activity = v.Board.Activity
	}
	c.Nudges.DigestTime = strings.TrimSpace(v.Nudges.DigestTime)
	c.Nudges.QuietHours = strings.TrimSpace(v.Nudges.QuietHours)
	if v.Nudges.SpaceQuietHours != nil {
		c.Nudges.SpaceQuietHours = v.Nudges.SpaceQuietHours
	}
	c.Scan.Paths = cleanList(v.Scan.Paths)
	c.Scan.Ignore = cleanList(v.Scan.Ignore)
	c.Scan.Depth = v.Scan.Depth
	if c.Scan.Interval, err = parseOptDuration("scan.interval", v.Scan.Interval); err != nil {
		return c, err
	}
	c.Git.Fetch = v.Git.Fetch
	c.Git.Repos = cleanList(v.Git.Repos)
	c.Git.Pinned = cleanList(v.Git.Pinned)
	c.Git.Hidden = cleanList(v.Git.Hidden)
	if c.Git.LooseEnds.WorktreeAfter, err = parseOptDuration("git.loose_ends.worktree_after", v.Git.LooseEnds.WorktreeAfter); err != nil {
		return c, err
	}
	if c.Git.LooseEnds.StashAfter, err = parseOptDuration("git.loose_ends.stash_after", v.Git.LooseEnds.StashAfter); err != nil {
		return c, err
	}
	if c.Git.LooseEnds.UnpushedAfter, err = parseOptDuration("git.loose_ends.unpushed_after", v.Git.LooseEnds.UnpushedAfter); err != nil {
		return c, err
	}
	c.Saves.Paths = cleanList(v.Saves.Paths)
	c.Saves.Ignore = cleanList(v.Saves.Ignore)
	if c.Saves.Debounce, err = parseOptDuration("file_save.debounce", v.Saves.Debounce); err != nil {
		return c, err
	}
	c.Web.Enabled = v.Web.Enabled
	c.Web.Addr = strings.TrimSpace(v.Web.Addr)
	c.Web.Hosts = cleanList(v.Web.Hosts)
	c.Metrics.Enabled = v.Metrics.Enabled
	c.Metrics.Addr = strings.TrimSpace(v.Metrics.Addr)
	c.Mesh.Enabled = v.Mesh.Enabled
	c.Mesh.Name = strings.TrimSpace(v.Mesh.Name)
	c.Mesh.Listen = strings.TrimSpace(v.Mesh.Listen)
	c.Mesh.Transport = strings.TrimSpace(v.Mesh.Transport)
	if c.Mesh.Interval, err = parseOptDuration("mesh.interval", v.Mesh.Interval); err != nil {
		return c, err
	}
	c.LLM.URL = strings.TrimSpace(v.LLM.URL)
	c.LLM.Model = strings.TrimSpace(v.LLM.Model)
	c.LLM.APIKeyEnv = strings.TrimSpace(v.LLM.APIKeyEnv)
	c.Handoff.Dir = strings.TrimSpace(v.Handoff.Dir)
	c.Sources.GitLab.Enabled = v.Sources.GitLab.Enabled
	c.Sources.GitLab.URL = strings.TrimSpace(v.Sources.GitLab.URL)
	c.Sources.GitLab.TokenEnv = strings.TrimSpace(v.Sources.GitLab.TokenEnv)
	if c.Sources.GitLab.Interval, err = parseOptDuration("sources.gitlab.interval", v.Sources.GitLab.Interval); err != nil {
		return c, err
	}
	c.Sources.GitHub.Enabled = v.Sources.GitHub.Enabled
	c.Sources.GitHub.URL = strings.TrimSpace(v.Sources.GitHub.URL)
	c.Sources.GitHub.TokenEnv = strings.TrimSpace(v.Sources.GitHub.TokenEnv)
	if c.Sources.GitHub.Interval, err = parseOptDuration("sources.github.interval", v.Sources.GitHub.Interval); err != nil {
		return c, err
	}
	c.Sources.ClaudeCode = config.ToolSource{Enabled: v.Sources.ClaudeCode.Enabled, Dir: strings.TrimSpace(v.Sources.ClaudeCode.Dir)}
	c.Sources.Codex = config.ToolSource{Enabled: v.Sources.Codex.Enabled, Dir: strings.TrimSpace(v.Sources.Codex.Dir)}
	c.Sources.Cursor = config.ToolSource{Enabled: v.Sources.Cursor.Enabled, Dir: strings.TrimSpace(v.Sources.Cursor.Dir)}
	if v.ProjectSpaces != nil {
		c.ProjectSpaces = v.ProjectSpaces
	}
	if v.Spaces != nil {
		c.Spaces = v.Spaces
	}
	return c, c.Validate()
}

func cleanList(xs []string) []string {
	var out []string
	for _, s := range xs {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
