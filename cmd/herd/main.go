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
	stdout io.Writer
	stderr io.Writer
}

type command struct {
	name    string
	args    string
	summary string
	run     func(e env, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"daemon", "", "run the background daemon in the foreground", cmdDaemon},
		{"tui", "[--space s]", "open the terminal UI", cmdTUI},
		{"status", "", "check the daemon is running", cmdStatus},
		{"add", "[--note] [--space s] [--tag t] [--parent ref] <title>", "capture a task or note", cmdAdd},
		{"auto", "[keep|dismiss <ref>]", "see the tasks Herd recorded for you, and keep or dismiss them", cmdAuto},
		{"mcp", "[--tool name]", "the MCP server a tool starts to report its plans to Herd", cmdMCP},
		{"nudge", "[--space s] [keep|park|later <ref> | drop <ref> <why> | snooze <ref> <1d|1w|date>]", "show or answer the one gentle question Herd has", cmdNudge},
		{"recap", "[--by project|day|tool] [--space s] [--back weeks]", "the Friday recap of a week, as Markdown to paste", cmdRecap},
		{"graph", "[--by people|tools] [--space s]", "each open plan once, by repo, with who made it and its notes", cmdGraph},
		{"resume", "<ref>", "pick up where you left off on a task", cmdResume},
		{"send", "<ref> [clipboard|editor|file [dir]|<plugin>]", "hand a plan to another tool", cmdSend},
		{"timebox", "[start <ref> [25m] | pause|resume|cancel <ref> | extend <ref> <10m>]", "put a time box on a task, or list them", cmdTimebox},
		{"digest", "[--space s]", "today's digest: a win, what waits on you, what's going cold", cmdDigest},
		{"capture", "[text]", "save a half-thought to the inbox (reads stdin if no text)", cmdCapture},
		{"promote", "<ref>", "turn a captured note into a task", cmdPromote},
		{"file", "<ref> <parent>", "file a captured note under a task, folder or file", cmdFile},
		{"clear", "<ref>", "delete a note you no longer need", cmdClear},
		{"ls", "[--notes] [--all] [--state s] [--space s]", "list tasks", cmdList},
		{"board", "[--space s] [--parked]", "show the Today strip and the board", cmdBoard},
		{"today", "[--space s]", "show at most three things for today", cmdToday},
		{"inbox", "", "list free-floating notes", cmdInbox},
		{"show", "<ref>", "show one item", cmdShow},
		{"edit", "<ref> [--title t] [--space s] [--tag t] [--timeout 4h] [--pin|--unpin] [--body-file f]", "change an item", cmdEdit},
		{"link", "<ref> key=value...", "link an item to a repo, branch or worktree (empty value unlinks)", cmdLink},
		{"move", "<ref> <state>", "change a task's state", cmdMove},
		{"undo", "<ref>", "put a task that went cold back in Doing", cmdUndo},
		{"repos", "[review]", "repos found by discovery", cmdRepos},
		{"loose", "[dismiss <id> | link <id> <task>]", "work Herd couldn't link to a task", cmdLoose},
		{"drop", "<ref> <reason>", "drop a task, saying why", cmdDrop},
		{"search", "[--space s] [--state s] <words>", "search everything", cmdSearch},
		{"rescan", "", "re-read item files edited outside Herd", cmdRescan},
		{"service", "print|install", "start the daemon at login", cmdService},
		{"mesh", "[init <name> | invite <name> [dir] | join <dir> | conflicts | resolve <ref> keep|other|--body-file f]", "sync with your other machines: status, certs and conflicts", cmdMesh},
		{"drift", "", "repos on more than one of your machines, and whether they drifted apart", cmdDrift},
		{"plugins", "[describe <name>]", "list plugins, or ask one what it is", cmdPlugins},
		{"states", "", "list lifecycle states and their board column", cmdStates},
		{"version", "", "print the version", cmdVersion},
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	e := env{stdout: stdout, stderr: stderr}
	for len(args) > 0 && args[0] == "--home" {
		if len(args) < 2 {
			fmt.Fprintln(stderr, "herd: --home needs a folder")
			return 2
		}
		e.home, args = args[1], args[2:]
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(stdout)
		return 0
	}
	if args[0] == "--version" {
		args[0] = "version"
	}
	if e.home == "" {
		h, err := config.Home()
		if err != nil {
			fmt.Fprintln(stderr, "herd:", err)
			return 1
		}
		e.home = h
	}
	for _, c := range commands {
		if c.name != args[0] {
			continue
		}
		err := c.run(e, args[1:])
		switch {
		case err == nil:
			return 0
		case errors.Is(err, errUsage), errors.Is(err, flag.ErrHelp):
			fmt.Fprintf(stderr, "usage: herd %s %s\n", c.name, c.args)
			return 2
		default:
			fmt.Fprintln(stderr, "herd:", err)
			return 1
		}
	}
	fmt.Fprintf(stderr, "herd: unknown command %q\n\n", args[0])
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Herd your projects before they scatter.\n\nUsage: herd [--home dir] <command>\n\n")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-8s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, "\nItems are referred to by their id or its last few characters.\n")
}
