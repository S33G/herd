// Package config loads Herd's machine config (~/.herd/config.yaml) and
// per-repo config (.herd/config.yaml), with repo values overriding the
// machine's for that repo.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"herd/internal/contract"
	"herd/internal/daytime"
	"herd/internal/item"
)

// Config is the machine config. Every module is off by default.
type Config struct {
	Scan   Scan                `yaml:"scan"`
	Board  Board               `yaml:"board"`
	Notes  Notes               `yaml:"notes"`
	Spaces map[string][]string `yaml:"spaces"` // space name -> folders auto-tagged to it
	// ProjectSpaces pins a project (repo path) to one space. An explicit
	// space wins over folder auto-tagging in spaces inheritance.
	ProjectSpaces map[string]string `yaml:"project_spaces"`
	Nudges        Nudges            `yaml:"nudges"`
	Modules       Modules           `yaml:"modules"`
	LLM           LLM               `yaml:"llm"`
	Git           Git               `yaml:"git"`
	Saves         FileSave          `yaml:"file_save"`
	Web           Web               `yaml:"web"`
	Metrics       Listen            `yaml:"metrics"`
	Mesh          Mesh              `yaml:"mesh"`
	Plugins       Plugins           `yaml:"plugins"`
	Sources       Sources           `yaml:"sources"`
	Handoff       Handoff           `yaml:"handoff"`
}

// Scan configures repo discovery.
type Scan struct {
	Paths    []string      `yaml:"paths"`
	Ignore   []string      `yaml:"ignore"`
	Depth    int           `yaml:"depth"`
	Interval item.Duration `yaml:"interval"`
}

// Board configures the Kanban board.
type Board struct {
	DoingTimeout   item.Duration   `yaml:"doing_timeout"`
	ColdNudgeAfter item.Duration   `yaml:"cold_nudge_after"`
	Activity       map[string]bool `yaml:"activity"` // commits, pushes, saves, edits, sessions
}

// ActivityOn reports whether an activity source counts. Unlisted ones do.
func (b Board) ActivityOn(name string) bool {
	on, ok := b.Activity[name]
	return !ok || on
}

// Notes are the display toggles for notes. All on by default.
type Notes struct {
	Show         bool `yaml:"show"`          // show notes at all
	Nest         bool `yaml:"nest"`          // show notes under their parent task
	FreeFloating bool `yaml:"free_floating"` // show notes with no parent (the inbox)
	FromTools    bool `yaml:"from_tools"`    // show notes written by connected tools
}

// Nudges configures nudges and the daily digest.
type Nudges struct {
	DigestTime      string            `yaml:"digest_time"`       // "09:00"; empty means no digest
	QuietHours      string            `yaml:"quiet_hours"`       // "18:00-08:30"
	SpaceQuietHours map[string]string `yaml:"space_quiet_hours"` // space -> "18:00-08:30" or "weekends"
}

// Modules switches optional modules on. All default to off.
type Modules struct {
	AutoRecord     bool `yaml:"auto_record"`
	Discovery      bool `yaml:"discovery"`
	FileSave       bool `yaml:"file_save"`
	LooseEnds      bool `yaml:"worktrees_and_stashes"`
	Timebox        bool `yaml:"timebox"`
	QuickCapture   bool `yaml:"quick_capture"`
	SessionResume  bool `yaml:"session_resume"`
	Churn          bool `yaml:"churn"`
	TokenSpend     bool `yaml:"token_spend"`
	LocalLLM       bool `yaml:"local_llm"`
	Handoff        bool `yaml:"handoff"`
	MCP            bool `yaml:"mcp"`
	Divergence     bool `yaml:"divergence"`
	DuplicateRepos bool `yaml:"duplicate_repos"`
}

// LLM points at an optional local model runtime (Ollama or any
// OpenAI-compatible server). Used only for nicer titles. The API key is
// read from an environment variable or ~/.herd/secrets/llm_api_key (0600),
// never stored in config.yaml.
type LLM struct {
	URL       string `yaml:"url"`
	Model     string `yaml:"model"`
	APIKeyEnv string `yaml:"api_key_env"`
}

// Git configures how Herd reads repos.
type Git struct {
	Fetch bool `yaml:"fetch"` // opt-in background fetch; off by default
	// Repos are watched whether or not discovery is on. Repos linked from a
	// task are watched too.
	Repos []string `yaml:"repos"`
	// Pinned projects float to the top of project lists in the UI.
	Pinned []string `yaml:"pinned"`
	// Hidden projects are unwatched and excluded from discovery and UI lists
	// until unhidden.
	Hidden []string `yaml:"hidden"`
	// LooseEnds set when left-over work counts as a loose end. Used only
	// when modules.worktrees_and_stashes is on; zero means the default.
	LooseEnds LooseEndAges `yaml:"loose_ends"`
}

// LooseEndAges say how long work may sit before Herd flags it.
type LooseEndAges struct {
	WorktreeAfter item.Duration `yaml:"worktree_after"` // a linked worktree with no new commits; default 14d
	StashAfter    item.Duration `yaml:"stash_after"`    // a stash; default 30d
	UnpushedAfter item.Duration `yaml:"unpushed_after"` // commits not on the remote; default 2d
}

// FileSave configures file-save detection, used when modules.file_save
// is on.
type FileSave struct {
	// Paths to watch as well as every watched repo.
	Paths []string `yaml:"paths"`
	// Ignore lists folder or file names (or globs) to skip anywhere.
	Ignore []string `yaml:"ignore"`
	// Debounce is how long a file must be quiet before a write counts as
	// a save. Zero means half a second.
	Debounce item.Duration `yaml:"debounce"`
}

// Listen is an optional network listener. Off unless enabled.
type Listen struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

// Web configures the optional web UI.
type Web struct {
	Enabled bool     `yaml:"enabled"`
	Addr    string   `yaml:"addr"`  // localhost unless you choose otherwise
	Hosts   []string `yaml:"hosts"` // other names it is reached by, such as a tailnet name
}

// Mesh configures sync between your own machines.
type Mesh struct {
	Enabled   bool            `yaml:"enabled"`
	Name      string          `yaml:"name"`      // this machine's name
	Listen    string          `yaml:"listen"`    // e.g. 100.64.0.2:7071 on a tailnet
	Transport string          `yaml:"transport"` // mtls (default) or plain (only over WireGuard or Tailscale)
	Peers     []contract.Peer `yaml:"peers"`
	Interval  item.Duration   `yaml:"interval"`
}

// Plugins lists enabled plugins and the checksum each was enabled with.
type Plugins struct {
	Dir     string            `yaml:"dir"`
	Enabled map[string]string `yaml:"enabled"` // name -> sha256 of the binary
}

// Sources configures optional context sources.
type Sources struct {
	GitLab     HostSource `yaml:"gitlab"`
	GitHub     HostSource `yaml:"github"`
	ClaudeCode ToolSource `yaml:"claude_code"`
	Codex      ToolSource `yaml:"codex"`
	Cursor     ToolSource `yaml:"cursor"`
}

// HostSource is a Git host API. The token is read from an environment
// variable, never stored in config.
type HostSource struct {
	Enabled  bool          `yaml:"enabled"`
	URL      string        `yaml:"url"`
	TokenEnv string        `yaml:"token_env"`
	Interval item.Duration `yaml:"interval"`
}

// ToolSource is an AI tool connector.
type ToolSource struct {
	Enabled bool   `yaml:"enabled"`
	Dir     string `yaml:"dir"` // where the tool keeps its local data; default per tool
}

// Handoff configures Send to tool targets.
type Handoff struct {
	Dir string `yaml:"dir"` // default folder for the file target
}

// Default returns the config used when no file exists.
func Default() Config {
	return Config{
		Saves:   FileSave{Ignore: []string{"node_modules", "vendor", "build", "dist", "target", ".venv", "*.swp", "*~"}},
		Scan:    Scan{Ignore: []string{"node_modules", "vendor", "build", "dist", "target", ".venv"}, Depth: 4, Interval: item.Duration(10 * time.Minute)},
		Board:   Board{DoingTimeout: item.Duration(72 * time.Hour), ColdNudgeAfter: item.Duration(14 * 24 * time.Hour)},
		Notes:   Notes{Show: true, Nest: true, FreeFloating: true, FromTools: true},
		Web:     Web{Addr: "127.0.0.1:7070"},
		Metrics: Listen{Addr: "127.0.0.1:9477"},
		Mesh:    Mesh{Transport: "mtls", Interval: item.Duration(30 * time.Second)},
	}
}

// MeshDir is the folder under home holding this machine's mesh cert and,
// on the machine that started the mesh, its CA.
func MeshDir(home string) string { return filepath.Join(home, "mesh") }

// Home returns Herd's home folder: $HERD_HOME, or ~/.herd.
func Home() (string, error) {
	if h := os.Getenv("HERD_HOME"); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home folder: %w", err)
	}
	return filepath.Join(u, ".herd"), nil
}

// Load reads the machine config from home/config.yaml. A missing file
// gives the defaults. Unknown fields are an error, to catch typos.
func Load(home string) (Config, error) {
	cfg, err := LoadUnexpanded(home)
	if err != nil {
		return cfg, err
	}
	if cfg.Plugins.Dir == "" {
		cfg.Plugins.Dir = filepath.Join(home, "plugins")
	}
	return cfg.expand(), nil
}

// LoadUnexpanded reads home/config.yaml without expanding leading ~ paths,
// so editors can show and save the paths the user wrote.
func LoadUnexpanded(home string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(filepath.Join(home, "config.yaml")) //nolint:gosec // the user's own config
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return cfg, err
	default:
		if err := decodeStrict(data, &cfg); err != nil {
			return cfg, fmt.Errorf("%s: %w", filepath.Join(home, "config.yaml"), err)
		}
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("%s: %w", filepath.Join(home, "config.yaml"), err)
	}
	return cfg, nil
}

// ParseYAML decodes raw YAML onto Default() and validates it.
func ParseYAML(raw string) (Config, error) {
	cfg := Default()
	if err := decodeStrict([]byte(raw), &cfg); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// MarshalYAML encodes cfg as YAML.
func MarshalYAML(cfg Config) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		_ = enc.Close()
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Validate checks fields that have format or range rules.
func (c Config) Validate() error {
	if err := c.Nudges.check(); err != nil {
		return err
	}
	if c.Scan.Depth < 0 {
		return fmt.Errorf("scan.depth: must be 0 or greater")
	}
	if c.Mesh.Transport != "" && c.Mesh.Transport != "mtls" && c.Mesh.Transport != "plain" {
		return fmt.Errorf("mesh.transport: want mtls or plain, got %q", c.Mesh.Transport)
	}
	return nil
}

// Save validates cfg and writes it atomically to home/config.yaml.
func Save(home string, cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	body, err := MarshalYAML(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, "config-*.yaml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(home, "config.yaml")); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (n Nudges) check() error {
	if n.DigestTime != "" {
		if err := daytime.CheckClock(n.DigestTime); err != nil {
			return fmt.Errorf("nudges.digest_time: %w", err)
		}
	}
	if err := daytime.CheckQuiet(n.QuietHours); err != nil {
		return fmt.Errorf("nudges.quiet_hours: %w", err)
	}
	for space, q := range n.SpaceQuietHours {
		if err := daytime.CheckQuiet(q); err != nil {
			return fmt.Errorf("nudges.space_quiet_hours.%s: %w", space, err)
		}
	}
	return nil
}

func decodeStrict(data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(v)
}

func (c Config) expand() Config {
	for i, p := range c.Scan.Paths {
		c.Scan.Paths[i] = ExpandHome(p)
	}
	for k, dirs := range c.Spaces {
		for i, d := range dirs {
			c.Spaces[k][i] = ExpandHome(d)
		}
	}
	c.Plugins.Dir = ExpandHome(c.Plugins.Dir)
	c.Handoff.Dir = ExpandHome(c.Handoff.Dir)
	for _, src := range []*ToolSource{&c.Sources.ClaudeCode, &c.Sources.Codex, &c.Sources.Cursor} {
		src.Dir = ExpandHome(src.Dir)
	}
	return c
}

// ExpandHome replaces a leading ~ with the user's home folder.
func ExpandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(u, strings.TrimPrefix(p, "~"))
}

// ProjectSpace returns the space pinned to path, or "" if none. Keys may be
// written with a leading ~ or a trailing slash; both sides are normalised
// before matching so the lookup is forgiving.
func (c Config) ProjectSpace(path string) string {
	if len(c.ProjectSpaces) == 0 {
		return ""
	}
	want := normPathKey(path)
	for raw, space := range c.ProjectSpaces {
		if normPathKey(raw) == want {
			return space
		}
	}
	return ""
}

// normPathKey expands a leading ~ and cleans a path so map keys and lookups
// compare equal regardless of how they were written.
func normPathKey(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(ExpandHome(p))
}

// SpacesFor returns the spaces whose folders contain path.
func (c Config) SpacesFor(path string) []string {
	var out []string
	for name, dirs := range c.Spaces {
		for _, d := range dirs {
			if within(path, d) {
				out = append(out, name)
				break
			}
		}
	}
	sortStrings(out)
	return out
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func sortStrings(xs []string) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

// Repo is a repo's .herd/config.yaml. Fields left out inherit the machine
// config.
type Repo struct {
	DoingTimeout *item.Duration  `yaml:"doing_timeout"`
	Spaces       []string        `yaml:"spaces"`
	Ignore       []string        `yaml:"ignore"`
	Modules      map[string]bool `yaml:"modules"`
}

// LoadRepo reads repoRoot/.herd/config.yaml. A missing file is not an error.
func LoadRepo(repoRoot string) (Repo, error) {
	var r Repo
	path := filepath.Join(repoRoot, ".herd", "config.yaml")
	data, err := os.ReadFile(path) //nolint:gosec // a repo's own .herd/config.yaml
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := decodeStrict(data, &r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// DoingTimeoutFor returns the repo's timeout override, or the machine default.
func (c Config) DoingTimeoutFor(r Repo) time.Duration {
	if r.DoingTimeout != nil && *r.DoingTimeout > 0 {
		return time.Duration(*r.DoingTimeout)
	}
	return time.Duration(c.Board.DoingTimeout)
}

// RepoPaths returns the configured repos with ~ expanded.
func (g Git) RepoPaths() []string {
	return expandPaths(g.Repos)
}

// PinnedPaths returns the pinned repo paths with ~ expanded.
func (g Git) PinnedPaths() []string {
	return expandPaths(g.Pinned)
}

// HiddenPaths returns the hidden/unwatched repo paths with ~ expanded.
func (g Git) HiddenPaths() []string {
	return expandPaths(g.Hidden)
}

// IsPinned reports whether path matches any pinned project.
func (g Git) IsPinned(path string) bool {
	return containsPath(g.Pinned, path)
}

// IsHidden reports whether path matches any hidden/unwatched project.
func (g Git) IsHidden(path string) bool {
	return containsPath(g.Hidden, path)
}

func expandPaths(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, filepath.Clean(ExpandHome(r)))
		}
	}
	return out
}

func containsPath(list []string, target string) bool {
	clean := filepath.Clean(ExpandHome(strings.TrimSpace(target)))
	if clean == "" || clean == "." {
		return false
	}
	for _, item := range list {
		if filepath.Clean(ExpandHome(strings.TrimSpace(item))) == clean {
			return true
		}
	}
	return false
}
