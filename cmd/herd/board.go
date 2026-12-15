package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"herd/internal/api"
	"herd/internal/display"
	"herd/internal/lifecycle"
)

func cmdEdit(e env, args []string) error {
	if len(args) < 1 {
		return errUsage
	}
	ref := args[0]
	fs := flags("edit")
	title := fs.String("title", "", "new title")
	bodyFile := fs.String("body-file", "", "read the body from a file (- for stdin)")
	timeout := fs.String("timeout", "", "Doing timeout for this task, e.g. 4h or 2d (none to clear)")
	parent := fs.String("parent", "", "parent item, folder or file")
	pin := fs.Bool("pin", false, "pin to the Today strip")
	unpin := fs.Bool("unpin", false, "unpin")
	var spaces, tags multi
	fs.Var(&spaces, "space", "replace the spaces (repeatable)")
	fs.Var(&tags, "tag", "replace the tags (repeatable)")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	var req api.EditRequest
	set := map[string]bool{}
	fs.Visit(func(f *flagT) { set[f.Name] = true })
	if set["title"] {
		req.Title = title
	}
	if set["body-file"] {
		var data []byte
		var err error
		if *bodyFile == "-" {
			data, err = io.ReadAll(os.Stdin)
		} else {
			data, err = os.ReadFile(*bodyFile)
		}
		if err != nil {
			return err
		}
		body := string(data)
		req.Body = &body
	}
	if set["timeout"] {
		v := *timeout
		if v == "none" {
			v = ""
		}
		req.DoingTimeout = &v
	}
	if set["parent"] {
		req.Parent = parent
	}
	if set["space"] {
		s := []string(spaces)
		req.Spaces = &s
	}
	if set["tag"] {
		tg := []string(tags)
		req.Tags = &tg
	}
	switch {
	case *pin && *unpin:
		return errUsage
	case *pin, *unpin:
		v := *pin
		req.Pinned = &v
	}
	it, err := client(e).Edit(context.Background(), ref, req)
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdLink(e env, args []string) error {
	if len(args) < 2 {
		return errUsage
	}
	links := map[string]string{}
	for _, kv := range args[1:] {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return errUsage
		}
		links[k] = v
	}
	it, err := client(e).Edit(context.Background(), args[0], api.EditRequest{Links: links})
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func cmdUndo(e env, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	it, err := client(e).Undo(context.Background(), args[0])
	if err != nil {
		return err
	}
	printRows(e.stdout, []api.Item{it})
	return nil
}

func boardFlags(name string, args []string) (space string, parked bool, err error) {
	fs := flags(name)
	sp := fs.String("space", "", "only this space")
	pk := fs.Bool("parked", false, "show parked tasks")
	if err := parse(fs, args); err != nil {
		return "", false, err
	}
	return *sp, *pk, nil
}

func cmdBoard(e env, args []string) error {
	space, parked, err := boardFlags("board", args)
	if err != nil {
		return err
	}
	b, err := client(e).Board(context.Background(), space, parked)
	if err != nil {
		return err
	}
	home := userHome()
	fmt.Fprintf(e.stdout, "TODAY (%d)\n", len(b.Today))
	for _, be := range b.Today {
		st := lifecycle.State(be.State)
		var tail []string
		if p := display.ShortPath(be.Links["repo"], home); p != "" {
			tail = append(tail, p)
		}
		if be.Breadcrumb != "" {
			tail = append(tail, be.Breadcrumb)
		}
		line := fmt.Sprintf("  %s %s  %-28s", st.Glyph(), be.ShortID, be.Title)
		if len(tail) > 0 {
			line += " " + strings.Join(tail, " · ")
		}
		fmt.Fprintln(e.stdout, strings.TrimRight(line, " "))
	}
	fmt.Fprintln(e.stdout)

	section := func(name string, es []api.BoardEntry) {
		fmt.Fprintf(e.stdout, "%s (%d)\n", strings.ToUpper(name), len(es))
		groups := display.GroupByProject(es, func(be api.BoardEntry) string { return be.Links["repo"] })
		grouped := display.HasLinked(groups)
		for _, g := range groups {
			indent := "  "
			if grouped {
				if g.Path != "" {
					fmt.Fprintf(e.stdout, "  %s  %s\n", g.Name, display.ShortPath(g.Path, home))
				} else {
					fmt.Fprintf(e.stdout, "  %s\n", g.Name)
				}
				indent = "    "
			}
			for _, be := range g.Items {
				st := lifecycle.State(be.State)
				line := fmt.Sprintf("%s%s %s  %-28s %s", indent, st.Glyph(), be.ShortID, be.Title, be.Breadcrumb)
				fmt.Fprintln(e.stdout, strings.TrimRight(line, " "))
			}
		}
		fmt.Fprintln(e.stdout)
	}
	section("todo", b.Todo)
	section("doing", b.Doing)
	section("done", b.Done)
	return nil
}

func cmdToday(e env, args []string) error {
	space, _, err := boardFlags("today", args)
	if err != nil {
		return err
	}
	b, err := client(e).Board(context.Background(), space, false)
	if err != nil {
		return err
	}
	if len(b.Today) == 0 {
		fmt.Fprintln(e.stdout, "Nothing for today. Enjoy it.")
		return nil
	}
	home := userHome()
	for _, be := range b.Today {
		st := lifecycle.State(be.State)
		line := fmt.Sprintf("%s %s  %s  (%s)", st.Glyph(), be.ShortID, be.Title, st.Label())
		if p := display.ShortPath(be.Links["repo"], home); p != "" {
			line += "  " + p
		}
		fmt.Fprintln(e.stdout, line)
	}
	return nil
}

func cmdInbox(e env, _ []string) error {
	notes, err := client(e).List(context.Background(), api.ListOptions{Type: "note"})
	if err != nil {
		return err
	}
	var free []api.Item
	for _, n := range notes {
		if n.Parent == "" {
			free = append(free, n)
		}
	}
	printGroupedRows(e.stdout, free)
	return nil
}
