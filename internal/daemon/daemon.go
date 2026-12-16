// Package daemon runs Herd's background process: it opens the item store
// and index under $HERD_HOME, starts the core and serves the local API
// until it is told to stop.
package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"herd/internal/aisource"
	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/daytime"
	"herd/internal/discover"
	"herd/internal/filesave"
	"herd/internal/git"
	"herd/internal/gitwatch"
	"herd/internal/hostsource"
	"herd/internal/index"
	"herd/internal/item"
	"herd/internal/leftover"
	"herd/internal/mesh"
	"herd/internal/metrics"
	"herd/internal/nudge"
	"herd/internal/plugin"
	"herd/internal/state"
	"herd/internal/store/fsstore"
	"herd/internal/store/multi"
	"herd/internal/web"
)

// Options configures a daemon run.
type Options struct {
	Home    string
	Clock   clock.Clock
	Version string
	// Logf receives one line per notable event. Nil discards them.
	Logf func(format string, args ...any)
	// Location is the time zone for quiet hours and the digest. Nil
	// means the machine's own.
	Location *time.Location
}

// ErrRestart is returned by Run when a clean restart was requested via the
// local API. Callers such as cmdDaemon loop and start Run again.
var ErrRestart = errors.New("daemon restart requested")

// SocketPath is where the API socket lives for a Herd home.
func SocketPath(home string) string { return filepath.Join(home, "herd.sock") }

// Run serves until ctx ends. It returns nil after a clean stop, or ErrRestart
// when restarted via POST /v1/restart.
func Run(ctx context.Context, o Options) error {
	outerLogf := o.Logf
	if outerLogf == nil {
		outerLogf = func(string, ...any) {}
	}
	logBuf := NewLogBuffer(o.Clock, 400)
	logBuf.LoadTail(filepath.Join(o.Home, "daemon.log"), 150)
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		logBuf.Append(msg)
		outerLogf("%s", msg)
	}
	cfg, err := config.Load(o.Home)
	if err != nil {
		return err
	}
	loc := o.Location
	if loc == nil {
		loc = time.Local
	}
	for _, d := range []string{"items", "state"} {
		if err := os.MkdirAll(filepath.Join(o.Home, d), 0o700); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	// Claim the socket first, so a second daemon stops before touching
	// anything.
	l, err := api.Listen(SocketPath(o.Home))
	if err != nil {
		return err
	}
	defer os.Remove(SocketPath(o.Home)) //nolint:errcheck // best effort on the way out

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	home, err := fsstore.Open(filepath.Join(o.Home, "items"))
	if err != nil {
		_ = l.Close()
		return err
	}
	store := multi.New(ctx, home)
	_ = store.Sync(startRepos(cfg)) // task-linked repos join on the first reload
	for path, perr := range store.Problems() {
		logf("skipping %s: %v", path, perr)
	}
	ix, err := index.Open(filepath.Join(o.Home, "state", "index.db"))
	if err != nil {
		_ = l.Close()
		return err
	}
	defer ix.Close() //nolint:errcheck // closing on the way out
	sdb, err := state.Open(filepath.Join(o.Home, "state", "state.db"))
	if err != nil {
		_ = l.Close()
		return err
	}
	defer sdb.Close() //nolint:errcheck // closing on the way out
	var c *core.Core
	watched := func() []string {
		if c == nil {
			return startRepos(cfg)
		}
		return watchedRepos(ctx, cfg, c)
	}
	var meshEngine *mesh.Engine
	var meshName, meshTransport string
	var reporter *repoReporter
	if cfg.Mesh.Enabled {
		reporter = &repoReporter{
			clk: o.Clock, fresh: max(time.Duration(cfg.Mesh.Interval), time.Minute), logf: logf,
			repos: func(ctx context.Context) []string { return watched() },
		}
		meshEngine, meshName, meshTransport, err = newMesh(o.Clock, o.Home, cfg.Mesh, home, sdb, reporter.JSON, logf)
		if err != nil {
			_ = l.Close()
			return fmt.Errorf("mesh: %w", err)
		}
		reporter.machine = meshName
	}
	plugins := loadPlugins(ctx, cfg, logf)
	targets := plugins.handoffs
	// Space inheritance follows config saved through the API, so a new
	// project pin applies to new items without a restart.
	var liveSpaces atomic.Pointer[config.Config]
	initial := spaceSettings(cfg)
	liveSpaces.Store(&initial)
	opts := core.Options{
		Clock: o.Clock, Store: store, Index: ix, State: sdb,
		DoingTimeout: time.Duration(cfg.Board.DoingTimeout), ActivityOn: cfg.Board.ActivityOn,
		SpacesFor:      func(p string) []string { return spacesFor(*liveSpaces.Load(), p) },
		FindRepos:      findRepos(cfg),
		QuickCapture:   cfg.Modules.QuickCapture,
		Timebox:        cfg.Modules.Timebox,
		SessionResume:  cfg.Modules.SessionResume,
		AutoRecord:     cfg.Modules.AutoRecord,
		MCP:            cfg.Modules.MCP,
		Churn:          cfg.Modules.Churn,
		TokenSpend:     cfg.Modules.TokenSpend,
		Handoff:        cfg.Modules.Handoff,
		HandoffDir:     cfg.Handoff.Dir,
		HandoffTargets: targets,
		WatchedRepos:   watched,
		OpenRepo: func(ctx context.Context, path string) (core.RepoReader, error) {
			return git.Open(ctx, path, "")
		},
		FileSave:   cfg.Modules.FileSave,
		TimeoutFor: func(repo string) time.Duration { return repoConfig(repo, logf).timeout(cfg) },
		Nudges: nudge.Rules{
			ColdAfter:       time.Duration(cfg.Board.ColdNudgeAfter),
			QuietHours:      cfg.Nudges.QuietHours,
			SpaceQuietHours: cfg.Nudges.SpaceQuietHours,
		},
		Location: loc,
	}
	if meshEngine != nil {
		opts.Mesh, opts.MeshName, opts.MeshTransport = meshEngine, meshName, meshTransport
		opts.Divergence, opts.Duplicates = cfg.Modules.Divergence, cfg.Modules.DuplicateRepos
		opts.RepoReport = reporter.Report
	}
	c, err = core.New(ctx, opts)
	if err != nil {
		_ = l.Close()
		return err
	}
	go sweepLoop(ctx, o.Clock, c, logf)
	if meshEngine != nil {
		go func() {
			if err := meshEngine.Run(ctx); err != nil {
				logf("mesh: %v", err)
			}
		}()
		logf("mesh on as %s over %s, %d peers", meshName, meshTransport, len(cfg.Mesh.Peers))
	}
	if cfg.Modules.Discovery {
		go discoveryLoop(ctx, o.Clock, time.Duration(cfg.Scan.Interval), c, logf)
	}
	go watchGit(ctx, o.Clock, cfg, c, logf)
	if cfg.Modules.LooseEnds {
		go leftoverLoop(ctx, o.Clock, cfg, c, logf)
	}
	if cfg.Modules.FileSave {
		go watchSaves(ctx, o.Clock, cfg, c, logf)
	}
	if cfg.Nudges.DigestTime != "" {
		go digestLoop(ctx, o.Clock, loc, cfg.Nudges.DigestTime, c, logf)
	}
	go reloadLoop(ctx, o.Clock, cfg, store, c, logf)
	startToolSources(ctx, o.Clock, cfg.Sources, c, sdb, logf)
	if cfg.Metrics.Enabled {
		if len(plugins.sinks) == 0 {
			logf("metrics is on, but no sink plugin is enabled: put herd-prometheus in %s and pin it", cfg.Plugins.Dir)
		}
		go publishMetrics(ctx, o.Clock, c, plugins.sinks, logf)
	}

	var restarting atomic.Bool
	apiHandler := api.NewServer(c, o.Clock, o.Version)
	if rawCfg, err := config.LoadUnexpanded(o.Home); err == nil {
		apiHandler.SetConfig(o.Home, rawCfg)
	} else {
		apiHandler.SetConfig(o.Home, cfg)
	}
	apiHandler.OnConfigApplied(func(next config.Config) {
		sp := spaceSettings(next)
		liveSpaces.Store(&sp)
	})
	apiHandler.SetDebug(api.DebugHooks{
		Home: o.Home,
		Logs: logBuf.Lines,
		Restart: func() {
			if restarting.CompareAndSwap(false, true) {
				logf("restart requested via API")
				go func() {
					<-o.Clock.After(120 * time.Millisecond)
					cancel()
				}()
			}
		},
	})
	srv := &http.Server{
		Handler:           apiHandler,
		ReadHeaderTimeout: 5 * time.Second,
		// Requests end with the daemon, so open event streams don't hold
		// up a stop.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 2)
	var webSrv *http.Server
	webURL := ""
	if cfg.Web.Enabled {
		if webSrv, webURL, err = serveWeb(ctx, cfg.Web, apiHandler, errc, logf); err != nil {
			return err
		}
		apiHandler.SetWeb(webURL)
	}
	go func() { errc <- srv.Serve(l) }()
	logf("herd %s listening on %s", o.Version, SocketPath(o.Home))
	if webURL != "" {
		logf("web UI on %s", webURL)
	} else {
		logf("web UI is off: set web.enabled: true in config.yaml")
	}

	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	logf("stopping")
	shutdown, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if webSrv != nil {
		_ = webSrv.Shutdown(shutdown)
	}
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if restarting.Load() {
		return ErrRestart
	}
	return nil
}

// loaded is the plugins the daemon started, by what they're for.
type loaded struct {
	handoffs map[string]contract.HandoffTarget
	sinks    map[string]contract.Sink
}

// loadPlugins starts each enabled, checksum-pinned plugin once, if a
// switched-on part of Herd uses its kind: hand-off targets for
// modules.handoff, sinks for metrics. They stop with ctx. Sinks are told
// where to listen through metrics.AddrEnv.
func loadPlugins(ctx context.Context, cfg config.Config, logf func(string, ...any)) loaded {
	out := loaded{handoffs: map[string]contract.HandoffTarget{}, sinks: map[string]contract.Sink{}}
	use := map[contract.Kind]bool{contract.KindHandoff: cfg.Modules.Handoff, contract.KindSink: cfg.Metrics.Enabled}
	if !use[contract.KindHandoff] && !use[contract.KindSink] {
		return out
	}
	found, err := plugin.Discover(cfg.Plugins.Dir)
	if err != nil {
		logf("plugins: %v", err)
		return out
	}
	env := metrics.AddrEnv + "=" + cmp.Or(cfg.Metrics.Addr, metrics.DefaultAddr)
	for _, cand := range found {
		if st, _ := plugin.Check(cand, cfg.Plugins.Enabled); st != plugin.Enabled {
			continue
		}
		p, err := plugin.Load(ctx, cand.Path, "", os.Stderr, env)
		if err != nil {
			logf("plugin %s: %v", cand.Name, err)
			continue
		}
		kind := p.Info().Kind
		if !use[kind] {
			_ = p.Close()
			continue
		}
		go func() { <-ctx.Done(); _ = p.Close() }()
		switch kind {
		case contract.KindHandoff:
			out.handoffs[cand.Name], _ = p.Handoff()
			logf("hand-off target %s loaded", cand.Name)
		case contract.KindSink:
			out.sinks[cand.Name], _ = p.Sink()
			logf("sink %s loaded", cand.Name)
		}
	}
	return out
}

// MetricsEvery is how often sinks are sent a fresh metrics snapshot.
const MetricsEvery = 15 * time.Second

// publishMetrics sends sinks a snapshot now and every MetricsEvery until
// ctx ends.
func publishMetrics(ctx context.Context, clk clock.Clock, c *core.Core, sinks map[string]contract.Sink, logf func(string, ...any)) {
	for {
		if snap, err := c.Metrics(ctx); err != nil {
			logf("metrics: %v", err)
		} else if body, err := json.Marshal(snap); err == nil {
			n := contract.Notice{Kind: metrics.NoticeKind, Text: string(body), Time: clk.Now()}
			for name, s := range sinks {
				if _, err := s.Deliver(ctx, n); err != nil && ctx.Err() == nil {
					logf("sink %s: %v", name, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(MetricsEvery):
		}
	}
}

// Backfill is how far back AI tool history is read the first time a
// source is switched on: a week, so the Friday recap has it.
const Backfill = 7 * 24 * time.Hour

// startToolSources starts the AI tool and Git host sources that are
// switched on. What they find goes through Record like every other event.
func startToolSources(ctx context.Context, clk clock.Clock, cfg config.Sources, c *core.Core, marks aisource.Bookmarks, logf func(string, ...any)) {
	home, _ := os.UserHomeDir()
	dir := func(name string, ts config.ToolSource) string {
		if ts.Dir != "" {
			return ts.Dir
		}
		return aisource.DefaultDir(name, runtime.GOOS, home, os.Getenv("APPDATA"))
	}
	since := clk.Now().Add(-Backfill)
	var sources []contract.Source
	if ts := cfg.ClaudeCode; ts.Enabled {
		sources = append(sources, &aisource.ClaudeCode{Dir: dir("claude_code", ts), Clock: clk, Marks: marks, Since: since, Logf: prefixed(logf, "claude code")})
	}
	if ts := cfg.Codex; ts.Enabled {
		sources = append(sources, &aisource.Codex{Dir: dir("codex", ts), Clock: clk, Marks: marks, Since: since, Logf: prefixed(logf, "codex")})
	}
	if ts := cfg.Cursor; ts.Enabled {
		sources = append(sources, &aisource.Cursor{Dir: dir("cursor", ts), Clock: clk, Marks: marks, Since: since, Logf: prefixed(logf, "cursor")})
	}
	sources = append(sources, hostSources(cfg, clk, marks, os.Getenv, logf)...)
	for _, src := range sources {
		name := src.Describe().Name
		logf("reading %s", name)
		go func() {
			err := src.Start(ctx, func(ev contract.Event) {
				if _, err := c.Record(ctx, ev); err != nil && ctx.Err() == nil {
					logf("%s: %v", name, err)
				}
			})
			if err != nil {
				logf("%s stopped: %v", name, err)
			}
		}()
	}
}

// HostPoll is how often a Git host is asked when its interval isn't set,
// and minHostPoll the least Herd will wait between asks.
const (
	HostPoll    = 5 * time.Minute
	minHostPoll = time.Minute
)

// hostSources builds the Git host sources that are switched on and have a
// token in their environment variable. The token never goes in config.
func hostSources(cfg config.Sources, clk clock.Clock, marks hostsource.Bookmarks, getenv func(string) string, logf func(string, ...any)) []contract.Source {
	var out []contract.Source
	add := func(name, defaultEnv string, hs config.HostSource, host func(token string) hostsource.Host) {
		if !hs.Enabled {
			return
		}
		env := hs.TokenEnv
		if env == "" {
			env = defaultEnv
		}
		token := getenv(env)
		if token == "" {
			logf("%s is on but $%s is empty, so Herd can't ask it anything", name, env)
			return
		}
		every := max(time.Duration(hs.Interval), minHostPoll)
		if hs.Interval == 0 {
			every = HostPoll
		}
		out = append(out, &hostsource.Source{Host: host(token), Every: every, Clock: clk, Marks: marks, Logf: prefixed(logf, name)})
	}
	client := &http.Client{Timeout: 30 * time.Second}
	add("github", "GITHUB_TOKEN", cfg.GitHub, func(tok string) hostsource.Host {
		return &hostsource.GitHub{URL: cfg.GitHub.URL, Token: tok, Client: client}
	})
	add("gitlab", "GITLAB_TOKEN", cfg.GitLab, func(tok string) hostsource.Host {
		return &hostsource.GitLab{URL: cfg.GitLab.URL, Token: tok, Client: client}
	})
	return out
}

func prefixed(logf func(string, ...any), name string) func(string, ...any) {
	return func(format string, a ...any) { logf(name+": "+format, a...) }
}

// serveWeb starts the web UI on its own TCP address, in front of the same
// API handler the socket serves, and returns its address as a URL.
func serveWeb(ctx context.Context, cfg config.Web, h http.Handler, errc chan<- error, logf func(string, ...any)) (*http.Server, string, error) {
	l, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, "", fmt.Errorf("web UI: %w", err)
	}
	addr := l.Addr().String()
	if host, _, _ := net.SplitHostPort(addr); !net.ParseIP(host).IsLoopback() {
		logf("web UI listens on %s, beyond this machine; add the names you reach it by to web.hosts", addr)
	}
	srv := &http.Server{
		Handler:           web.Handler(h, web.Options{Addr: addr, Hosts: cfg.Hosts}),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	return srv, "http://" + addr, nil
}

// SweepEvery is how often the daemon looks for quiet Doing tasks.
const SweepEvery = time.Minute

func sweepLoop(ctx context.Context, clk clock.Clock, c *core.Core, logf func(string, ...any)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-clk.After(SweepEvery):
		}
		moved, err := c.Sweep(ctx)
		if err != nil {
			logf("sweep: %v", err)
		}
		for _, it := range moved {
			logf("going cold: %s (%s)", it.Title, it.ShortID())
		}
	}
}

// watchGit feeds commits, branches and pushes from watched repos into the
// core. Watched repos are the ones in config plus any a task links to.
func watchGit(ctx context.Context, clk clock.Clock, cfg config.Config, c *core.Core, logf func(string, ...any)) {
	w := gitwatch.New(gitwatch.Options{
		Clock: clk,
		Repos: func() []string { return watchedRepos(ctx, cfg, c) },
		Logf:  logf,
	})
	_ = w.Start(ctx, func(ev contract.Event) {
		if _, err := c.Record(ctx, ev); err != nil {
			logf("record %s in %s: %v", ev.Kind, ev.Repo, err)
		}
	})
}

func watchedRepos(ctx context.Context, cfg config.Config, c *core.Core) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = filepath.Clean(config.ExpandHome(p))
		if filepath.IsAbs(p) && !seen[p] && !cfg.Git.IsHidden(p) {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, r := range cfg.Git.PinnedPaths() {
		add(r)
	}
	for _, r := range cfg.Git.RepoPaths() {
		add(r)
	}
	tasks, _ := c.List(ctx, contract.Filter{Type: item.Task})
	for _, t := range tasks {
		if r := t.Links["repo"]; r != "" {
			add(r)
		}
	}
	if cfg.Modules.Discovery {
		repos, _ := c.Repos(ctx)
		for _, r := range repos {
			add(r.Path)
		}
	}
	return out
}

// watchSaves feeds finished file saves into the core as activity, and
// holds nudges while a save is settling.
func watchSaves(ctx context.Context, clk clock.Clock, cfg config.Config, c *core.Core, logf func(string, ...any)) {
	w := filesave.New(filesave.Options{
		Clock: clk,
		Roots: func() []string {
			roots := watchedRepos(ctx, cfg, c)
			for _, p := range cfg.Saves.Paths {
				roots = append(roots, filepath.Clean(config.ExpandHome(p)))
			}
			return roots
		},
		Ignore:   cfg.Saves.Ignore,
		Debounce: time.Duration(cfg.Saves.Debounce),
		OnBusy:   c.SetEditing,
		Logf:     logf,
	})
	if err := w.Start(ctx, func(ev contract.Event) {
		if _, err := c.Record(ctx, ev); err != nil {
			logf("record save of %s: %v", ev.Path, err)
		}
	}); err != nil {
		logf("file saves: %v", err)
	}
}

// digestLoop announces the daily digest at its time each day.
func digestLoop(ctx context.Context, clk clock.Clock, loc *time.Location, at string, c *core.Core, logf func(string, ...any)) {
	for {
		now := clk.Now().In(loc)
		next, err := daytime.Next(now, at)
		if err != nil {
			logf("digest: %v", err) // config checks this, so it shouldn't happen
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(next.Sub(now)):
		}
		if err := c.AnnounceDigest(ctx); err != nil {
			logf("digest: %v", err)
		}
	}
}

// LeftoverEvery is how often watched repos are checked for stale
// worktrees, old stashes and unpushed work.
const LeftoverEvery = 10 * time.Minute

func leftoverLoop(ctx context.Context, clk clock.Clock, cfg config.Config, c *core.Core, logf func(string, ...any)) {
	ages := leftover.Ages{
		Worktree: time.Duration(cfg.Git.LooseEnds.WorktreeAfter),
		Stash:    time.Duration(cfg.Git.LooseEnds.StashAfter),
		Unpushed: time.Duration(cfg.Git.LooseEnds.UnpushedAfter),
	}
	for {
		for _, path := range watchedRepos(ctx, cfg, c) {
			if err := checkLeftovers(ctx, clk, path, ages, c); err != nil {
				logf("leftovers in %s: %v", path, err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(LeftoverEvery):
		}
	}
}

func checkLeftovers(ctx context.Context, clk clock.Clock, path string, ages leftover.Ages, c *core.Core) error {
	r, err := git.Open(ctx, path, "")
	if err != nil {
		return err
	}
	snap, err := r.Snapshot(ctx)
	if err != nil {
		return err
	}
	found, err := leftover.Find(ctx, r, snap, clk.Now(), ages)
	if err != nil {
		return err
	}
	return c.RecordLeftovers(ctx, path, found)
}

// DiscoverEvery is how often discovery rescans when scan.interval isn't set.
const DiscoverEvery = 5 * time.Minute

// findRepos returns the discovery scan, or nil when the module is off.
func findRepos(cfg config.Config) func() ([]string, error) {
	if !cfg.Modules.Discovery {
		return nil
	}
	roots := make([]string, 0, len(cfg.Scan.Paths))
	for _, p := range cfg.Scan.Paths {
		roots = append(roots, config.ExpandHome(p))
	}
	return func() ([]string, error) {
		return discover.Find(discover.Options{Roots: roots, Ignore: cfg.Scan.Ignore, Depth: cfg.Scan.Depth})
	}
}

func discoveryLoop(ctx context.Context, clk clock.Clock, every time.Duration, c *core.Core, logf func(string, ...any)) {
	if every <= 0 {
		every = DiscoverEvery
	}
	for {
		s, err := c.DiscoverRepos(ctx)
		switch {
		case err != nil:
			logf("discovery: %v", err)
		case s.First:
			logf("discovery: first scan recorded; review the repos it found")
		default:
			for _, p := range s.Added {
				logf("new repo: %s", p)
			}
			for _, p := range s.Removed {
				logf("repo gone: %s", p)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(every):
		}
	}
}

// ReloadEvery is how often the daemon re-reads repos' .herd folders, so
// edits there, including ones from git pull, show without a restart.
const ReloadEvery = 10 * time.Second

func reloadLoop(ctx context.Context, clk clock.Clock, cfg config.Config, store *multi.Store, c *core.Core, logf func(string, ...any)) {
	for {
		if err := store.Sync(watchedRepos(ctx, cfg, c)); err != nil {
			logf("reload .herd folders: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-clk.After(ReloadEvery):
		}
	}
}

// startRepos are the repos known before the core starts.
func startRepos(cfg config.Config) []string {
	out := []string{}
	for _, r := range cfg.Git.RepoPaths() {
		clean := filepath.Clean(r)
		if !cfg.Git.IsHidden(clean) {
			out = append(out, clean)
		}
	}
	return out
}

// repoSettings is a repo's .herd/config.yaml, read when needed so edits
// apply without a restart.
type repoSettings struct{ config.Repo }

func repoConfig(repo string, logf func(string, ...any)) repoSettings {
	r, err := config.LoadRepo(repo)
	if err != nil {
		logf("%v", err)
	}
	return repoSettings{r}
}

func (r repoSettings) timeout(cfg config.Config) time.Duration {
	if r.DoingTimeout != nil && *r.DoingTimeout > 0 {
		return time.Duration(*r.DoingTimeout)
	}
	return 0
}

// spacesFor gives a folder the space pinned to its project, or failing that
// the spaces the machine config maps it to, or the default spaces in its
// repo's .herd/config.yaml. An explicit project space wins.
// spaceSettings keeps just the parts of cfg that space inheritance reads,
// with folder paths expanded, as a copy that shares nothing with cfg.
func spaceSettings(cfg config.Config) config.Config {
	out := config.Config{
		Spaces:        make(map[string][]string, len(cfg.Spaces)),
		ProjectSpaces: make(map[string]string, len(cfg.ProjectSpaces)),
	}
	for name, dirs := range cfg.Spaces {
		ds := make([]string, len(dirs))
		for i, d := range dirs {
			ds[i] = config.ExpandHome(d)
		}
		out.Spaces[name] = ds
	}
	maps.Copy(out.ProjectSpaces, cfg.ProjectSpaces)
	return out
}

func spacesFor(cfg config.Config, p string) []string {
	p = config.ExpandHome(p)
	if sp := cfg.ProjectSpace(p); sp != "" {
		return []string{sp}
	}
	if sp := cfg.SpacesFor(p); len(sp) > 0 {
		return sp
	}
	if r, err := config.LoadRepo(p); err == nil {
		return r.Spaces
	}
	return nil
}
