package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/daemon"
	"herd/internal/display"
	"herd/internal/lifecycle"
	"herd/internal/service"
)

type flagT = flag.Flag

// multi is a repeatable string flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %w", errUsage, err)
	}
	return nil
}

func client(e env) *api.Client { return api.Dial(daemon.SocketPath(e.home)) }

func cmdDaemon(e env, args []string) error {
	fs := flags("daemon")
	home := fs.String("home", e.home, "Herd home folder")
	if err := parse(fs, args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		err := daemon.Run(ctx, daemon.Options{
			Home: *home, Clock: clock.Real{}, Version: version,
			Logf: func(f string, a ...any) { fmt.Fprintf(e.stderr, f+"\n", a...) },
		})
		if errors.Is(err, daemon.ErrRestart) {
			continue
		}
		return err
	}
}

func cmdStatus(e env, _ []string) error {
	h, err := client(e).Health(context.Background())
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "herd %s running since %s, %d items, home %s\n",
		h.Version, h.Started.Local().Format("2 Jan 15:04"), h.Items, e.home)
	if h.Web != "" {
		fmt.Fprintf(e.stdout, "web UI: %s\n", h.Web)
	} else {
		fmt.Fprintln(e.stdout, "web UI: off (set web.enabled: true in config.yaml)")
	}
	return nil
}

func cmdAdd(e env, args []string) error {
	fs := flags("add")
	note := fs.Bool("note", false, "capture a note instead of a task")
	parent := fs.String("parent", "", "parent item, folder or file")
	here := fs.Bool("here", true, "link a task to the repo and branch you're in")
	var spaces, tags, links multi
	fs.Var(&spaces, "space", "space (repeatable)")
	fs.Var(&tags, "tag", "tag (repeatable)")
	fs.Var(&links, "link", "key=value link (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	title := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(title) == "" {
		return errUsage
	}
	typ := "task"
	if *note {
		typ = "note"
	}
	linked := map[string]string{}
	if typ == "task" && *here {
		repo, branch := whereAmI(e.cwd)
		if repo != "" {
			linked["repo"] = repo
		}
		if branch != "" {
			linked["branch"] = branch
		}
	}
	for _, kv := range links {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return errUsage
		}
		linked[k] = v // a link given by hand beats the one found
	}
	for k, v := range linked {
		if v == "" {
			delete(linked, k)
		}
	}
	if len(linked) == 0 {
		linked = nil
	}
	it, err := client(e).Add(context.Background(), api.AddRequest{Type: typ, Title: title, Spaces: spaces, Tags: tags, Parent: *parent, Links: linked})
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	if r := it.Links["repo"]; r != "" {
		if b := it.Links["branch"]; b != "" {
			fmt.Fprintf(e.stdout, "  linked to %s on %s\n", r, b)
		} else {
			fmt.Fprintf(e.stdout, "  linked to %s\n", r)
		}
	}
	return nil
}

func cmdList(e env, args []string) error {
	fs := flags("ls")
	notes := fs.Bool("notes", false, "list notes instead of tasks")
	all := fs.Bool("all", false, "include done and dropped tasks")
	space := fs.String("space", "", "only this space")
	var states multi
	fs.Var(&states, "state", "only this state (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	o := api.ListOptions{Type: "task", States: states, Space: *space}
	if *notes {
		o.Type = "note"
	} else if len(states) == 0 && !*all {
		for _, s := range lifecycle.All() {
			if s.Column() != lifecycle.DoneColumn {
				o.States = append(o.States, string(s))
			}
		}
	}
	items, err := client(e).List(context.Background(), o)
	if err != nil {
		return err
	}
	printGroupedRows(e.stdout, items)
	return nil
}

func cmdShow(e env, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	it, err := client(e).Get(context.Background(), args[0])
	if err != nil {
		return err
	}
	printItem(e.stdout, it)
	return nil
}

func cmdMove(e env, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	it, err := client(e).Move(context.Background(), args[0], args[1], "")
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdDrop(e env, args []string) error {
	if len(args) < 2 {
		return errUsage
	}
	it, err := client(e).Move(context.Background(), args[0], string(lifecycle.Dropped), strings.Join(args[1:], " "))
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdSearch(e env, args []string) error {
	fs := flags("search")
	space := fs.String("space", "", "only this space")
	var states multi
	fs.Var(&states, "state", "only this state (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	text := strings.Join(fs.Args(), " ")
	if text == "" {
		return errUsage
	}
	items, err := client(e).Search(context.Background(), api.SearchOptions{Text: text, Space: *space, States: states, Limit: 50})
	if err != nil {
		return err
	}
	printGroupedRows(e.stdout, items)
	return nil
}

func cmdRescan(e env, _ []string) error { return client(e).Rescan(context.Background()) }

func cmdService(e env, args []string) error {
	if len(args) != 1 || (args[0] != "print" && args[0] != "install") {
		return errUsage
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	u, err := service.For(runtime.GOOS, bin, e.home, userHome)
	if err != nil {
		return err
	}
	if args[0] == "print" {
		fmt.Fprintf(e.stdout, "# %s\n%s", u.Path, u.Content)
		return nil
	}
	// The unit logs into the Herd home, and a service manager won't start
	// a job whose log folder is missing.
	for _, dir := range []string{e.home, filepath.Dir(u.Path)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(u.Path, u.Content, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "Wrote %s\nTo start it now and at every login, run:\n  %s\n", u.Path, u.Enable)
	return nil
}

func cmdStates(e env, _ []string) error {
	for _, s := range lifecycle.All() {
		fmt.Fprintf(e.stdout, "%-11s %s\n", s, s.Column())
	}
	return nil
}

func cmdVersion(e env, _ []string) error {
	fmt.Fprintf(e.stdout, "herd %s\n", version)
	return nil
}

func userHome() string {
	h, _ := os.UserHomeDir()
	return h
}

func printRows(w io.Writer, items []api.Item) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, it := range items {
		state := it.State
		if state == "" {
			state = it.Type
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", it.ShortID, state, it.Title, strings.Join(it.Spaces, ","))
	}
	_ = tw.Flush()
}

func printGroupedRows(w io.Writer, items []api.Item) {
	groups := display.GroupByProject(items, func(it api.Item) string { return it.Links["repo"] })
	if !display.HasLinked(groups) {
		printRows(w, items)
		return
	}
	home := userHome()
	for i, g := range groups {
		if i > 0 {
			fmt.Fprintln(w)
		}
		if g.Path != "" {
			fmt.Fprintf(w, "%s  %s\n", g.Name, display.ShortPath(g.Path, home))
		} else {
			fmt.Fprintln(w, g.Name)
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, it := range g.Items {
			state := it.State
			if state == "" {
				state = it.Type
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", it.ShortID, state, it.Title, strings.Join(it.Spaces, ","))
		}
		_ = tw.Flush()
	}
}

func printItem(w io.Writer, it api.Item) {
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(w, "%s: %s\n", k, v)
		}
	}
	line("id", it.ID)
	line("type", it.Type)
	line("title", it.Title)
	line("state", it.State)
	line("spaces", strings.Join(it.Spaces, ", "))
	line("parent", it.Parent)
	for _, k := range []string{"repo", "branch", "worktree"} {
		line(k, it.Links[k])
	}
	line("tags", strings.Join(it.Tags, ", "))
	line("created", it.Created.Local().Format("2 Jan 2006 15:04"))
	line("updated", it.Updated.Local().Format("2 Jan 2006 15:04"))
	line("breadcrumb", it.Breadcrumb)
	line("drop_reason", it.DropReason)
	if it.Body != "" {
		fmt.Fprintf(w, "\n%s", it.Body)
	}
}
