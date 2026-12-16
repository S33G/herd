// Command herd is the single Herd binary: the daemon and the quick
// commands that talk to it. See HERD-PLAN.md for what is planned.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"herd/internal/config"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// errUsage marks a mistake in how a command was called (exit code 2).
var errUsage = errors.New("usage")

type env struct {
	home   string
	cwd    string // the folder herd was run in
	stdout io.Writer
	stderr io.Writer
}

type option struct {
	flag string
	desc string
}

type command struct {
	group   string
	name    string
	args    string
	summary string
	options []option
	run     func(e env, args []string) error
}

var commandGroups = []string{
	"Board & Views",
	"Tasks & Workflow",
	"Capture & Notes",
	"Review & Activity",
	"Sync & Machines",
	"Daemon & Setup",
}

var commands []command

func init() {
	const (
		grpViews   = "Board & Views"
		grpTasks   = "Tasks & Workflow"
		grpCapture = "Capture & Notes"
		grpReview  = "Review & Activity"
		grpSync    = "Sync & Machines"
		grpDaemon  = "Daemon & Setup"
	)
	commands = []command{
		// Board & Views
		{grpViews, "tui", "[--space s]", "open the terminal UI", []option{
			{"--space <name>", "start in this space"},
		}, cmdTUI},
		{grpViews, "board", "[--space s] [--parked]", "show the Today strip and the board", []option{
			{"--space <name>", "only this space"},
			{"--parked", "include parked tasks"},
		}, cmdBoard},
		{grpViews, "today", "[--space s]", "show at most three things for today", []option{
			{"--space <name>", "only this space"},
		}, cmdToday},
		{grpViews, "ls", "[--notes] [--all] [--state s] [--space s]", "list tasks (or notes)", []option{
			{"--notes", "list notes instead of tasks"},
			{"--all", "include done and dropped tasks"},
			{"--state <state>", "only this state (repeatable)"},
			{"--space <name>", "only this space"},
		}, cmdList},
		{grpViews, "show", "<ref>", "show one item in full", nil, cmdShow},
		{grpViews, "search", "[--space s] [--state s] <words>", "search everything", []option{
			{"--space <name>", "only this space"},
			{"--state <state>", "only this state (repeatable)"},
		}, cmdSearch},
		{grpViews, "graph", "[--by people|tools] [--space s]", "each open plan once, by repo, with who made it and its notes", []option{
			{"--by <who>", "filter by people or tools"},
			{"--space <name>", "only this space"},
		}, cmdGraph},

		// Tasks & Workflow
		{grpTasks, "add", "[--note] [--space s] [--tag t] [--parent ref] [--link k=v] [--here=false] <title>", "capture a task or note; in a repo, a task is linked to it", []option{
			{"--note", "capture a note instead of a task"},
			{"--space <name>", "assign to space (repeatable)"},
			{"--tag <tag>", "add a tag (repeatable)"},
			{"--parent <ref>", "parent item, folder or file"},
			{"--link <k=v>", "link to a repo, branch or worktree (repeatable); beats the one found"},
			{"--here=false", "don't link the repo and branch you're in (main, master and trunk are never linked)"},
		}, cmdAdd},
		{grpTasks, "edit", "<ref> [--title t] [--space s] [--tag t] [--timeout 4h] [--pin|--unpin] [--body-file f]", "change an item", []option{
			{"--title <text>", "new title"},
			{"--space <name>", "replace spaces (repeatable)"},
			{"--tag <tag>", "replace tags (repeatable)"},
			{"--parent <ref>", "parent item, folder or file"},
			{"--timeout <dur>", "Doing timeout, e.g. 4h or 2d (none to clear)"},
			{"--pin / --unpin", "pin to or unpin from the Today strip"},
			{"--body-file <f>", "read the body from a file (- for stdin)"},
		}, cmdEdit},
		{grpTasks, "move", "<ref> <state>", "change a task's state", nil, cmdMove},
		{grpTasks, "undo", "<ref>", "undo the move Herd made on its own (went cold, or started by a commit)", nil, cmdUndo},
		{grpTasks, "drop", "<ref> <reason>", "drop a task, saying why", nil, cmdDrop},
		{grpTasks, "link", "<ref> key=value...", "link an item to a repo, branch or worktree (empty value unlinks)", nil, cmdLink},
		{grpTasks, "resume", "[ref]", "pick up where you left off; with no ref, the task for the repo and branch you're in", nil, cmdResume},
		{grpTasks, "timebox", "[start <ref> [25m] | pause|resume|cancel <ref> | extend <ref> <10m>]", "put a time box on a task, or list them", nil, cmdTimebox},
		{grpTasks, "send", "<ref> [clipboard|editor|file [dir]|<plugin>]", "hand a plan to another tool", nil, cmdSend},

		// Capture & Notes
		{grpCapture, "capture", "[text]", "save a half-thought to the inbox (reads stdin if no text)", nil, cmdCapture},
		{grpCapture, "inbox", "", "list free-floating notes", nil, cmdInbox},
		{grpCapture, "promote", "<ref>", "turn a captured note into a task", nil, cmdPromote},
		{grpCapture, "file", "<ref> <parent>", "file a captured note under a task, folder or file", nil, cmdFile},
		{grpCapture, "clear", "<ref>", "delete a note you no longer need", nil, cmdClear},

		// Review & Activity
		{grpReview, "nudge", "[--space s] [keep|park|later <ref> | drop <ref> <why> | snooze <ref> <1d|1w|date>]", "show or answer the one gentle question Herd has", []option{
			{"--space <name>", "only this space"},
		}, cmdNudge},
		{grpReview, "digest", "[--space s]", "today's digest: a win, what waits on you, what's going cold", []option{
			{"--space <name>", "only this space"},
		}, cmdDigest},
		{grpReview, "recap", "[--by project|day|tool] [--space s] [--back weeks]", "the Friday recap of a week, as Markdown to paste", []option{
			{"--by <group>", "group by project, day or tool"},
			{"--space <name>", "only this space"},
			{"--back <weeks>", "weeks back from this week"},
		}, cmdRecap},
		{grpReview, "loose", "[dismiss <id> | link <id> <task>]", "work Herd couldn't link to a task", nil, cmdLoose},
		{grpReview, "auto", "[keep|dismiss <ref>]", "see the tasks Herd recorded for you, and keep or dismiss them", nil, cmdAuto},
		{grpReview, "repos", "[review]", "repos found by discovery", nil, cmdRepos},

		// Sync & Machines
		{grpSync, "mesh", "[init <name> | invite <name> [dir] | join <dir> | conflicts | resolve <ref> keep|other|--body-file f]", "sync with your other machines: status, certs and conflicts", nil, cmdMesh},
		{grpSync, "drift", "", "repos on more than one of your machines, and whether they drifted apart", nil, cmdDrift},

		// Daemon & Setup
		{grpDaemon, "daemon", "[--home dir]", "run the background daemon in the foreground", []option{
			{"--home <dir>", "Herd home folder"},
		}, cmdDaemon},
		{grpDaemon, "status", "", "check the daemon is running", nil, cmdStatus},
		{grpDaemon, "service", "print|install", "start the daemon at login", nil, cmdService},
		{grpDaemon, "rescan", "", "re-read item files edited outside Herd", nil, cmdRescan},
		{grpDaemon, "plugins", "[describe <name>]", "list plugins, or ask one what it is", nil, cmdPlugins},
		{grpDaemon, "states", "", "list lifecycle states and their board column", nil, cmdStates},
		{grpDaemon, "mcp", "[--tool name]", "the MCP server a tool starts to report its plans to Herd", []option{
			{"--tool <name>", "name of the tool calling the MCP server"},
		}, cmdMCP},
		{grpDaemon, "version", "", "print the version", nil, cmdVersion},
	}
}

func findCommand(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func run(args []string, stdout, stderr io.Writer) int {
	cwd, _ := os.Getwd()
	return runIn(cwd, args, stdout, stderr)
}

// runIn runs herd as if started in the folder cwd.
func runIn(cwd string, args []string, stdout, stderr io.Writer) int {
	e := env{cwd: cwd, stdout: stdout, stderr: stderr}
	for len(args) > 0 && args[0] == "--home" {
		if len(args) < 2 {
			fmt.Fprintln(stderr, "herd: --home needs a folder")
			return 2
		}
		e.home, args = args[1], args[2:]
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		usage(stdout)
		return 0
	}
	if args[0] == "help" {
		if len(args) == 1 {
			usage(stdout)
			return 0
		}
		c, ok := findCommand(args[1])
		if !ok {
			fmt.Fprintf(stderr, "herd: unknown command %q\n\n", args[1])
			usage(stderr)
			return 2
		}
		commandHelp(stdout, c)
		return 0
	}
	if args[0] == "--version" {
		args[0] = "version"
	}
	c, ok := findCommand(args[0])
	if !ok {
		fmt.Fprintf(stderr, "herd: unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
	if len(args) >= 2 && (args[1] == "-h" || args[1] == "--help") {
		commandHelp(stdout, c)
		return 0
	}
	if e.home == "" {
		h, err := config.Home()
		if err != nil {
			fmt.Fprintln(stderr, "herd:", err)
			return 1
		}
		e.home = h
	}
	err := c.run(e, args[1:])
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		commandHelp(stdout, c)
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintf(stderr, "usage: herd %s", c.name)
		if c.args != "" {
			fmt.Fprintf(stderr, " %s", c.args)
		}
		fmt.Fprintln(stderr)
		return 2
	default:
		fmt.Fprintln(stderr, "herd:", err)
		return 1
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Herd your projects before they scatter.\n\nUsage: herd [--home dir] <command> [args]\n")
	for _, g := range commandGroups {
		fmt.Fprintf(w, "\n%s\n", g)
		for _, c := range commands {
			if c.group != g {
				continue
			}
			fmt.Fprintf(w, "  %-9s %s\n", c.name, c.summary)
		}
	}
	fmt.Fprint(w, "\nItems are referred to by their id or its last few characters.\nRun 'herd help <command>' for flags and usage.\n")
}

func commandHelp(w io.Writer, c command) {
	fmt.Fprintf(w, "%s\n\nUsage: herd %s", c.summary, c.name)
	if c.args != "" {
		fmt.Fprintf(w, " %s", c.args)
	}
	fmt.Fprintln(w)
	if len(c.options) > 0 {
		fmt.Fprintln(w, "\nOptions:")
		for _, o := range c.options {
			fmt.Fprintf(w, "  %-16s %s\n", o.flag, o.desc)
		}
	}
}
