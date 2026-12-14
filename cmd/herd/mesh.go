package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/transport"
)

func cmdMesh(e env, args []string) error {
	dir := config.MeshDir(e.home)
	clk := clock.Real{}
	switch {
	case len(args) == 0:
		return meshStatus(e, dir)
	case args[0] == "init" && len(args) == 2:
		return meshInit(e, clk, dir, args[1])
	case args[0] == "invite" && (len(args) == 2 || len(args) == 3):
		out := "herd-mesh-" + args[1]
		if len(args) == 3 {
			out = args[2]
		}
		return meshInvite(e, clk, dir, args[1], out)
	case args[0] == "join" && len(args) == 2:
		return meshJoin(e, dir, args[1])
	case args[0] == "conflicts" && len(args) == 1:
		return meshConflicts(e)
	case args[0] == "resolve" && len(args) >= 3:
		return meshResolve(e, args[1], args[2:])
	}
	return errUsage
}

func meshInit(e env, clk clock.Clock, dir, name string) error {
	if !transport.ValidName(name) {
		return fmt.Errorf("machine name %q: use lower case letters, digits and dashes", name)
	}
	for _, f := range []string{transport.CAKeyFile, transport.CertFile} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return fmt.Errorf("this machine already has a mesh in %s", dir)
		}
	}
	ca, err := transport.NewCA(clk, name)
	if err != nil {
		return err
	}
	id, err := ca.Issue(name)
	if err != nil {
		return err
	}
	if err := ca.Save(dir); err != nil {
		return err
	}
	if err := id.Save(dir); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "Started a mesh with %s as its first machine. The CA lives in %s.\n\n", name, dir)
	fmt.Fprintf(e.stdout, "For each other machine, run here:\n  herd mesh invite <name>\nthen copy the folder it makes to that machine and run herd mesh join there.\n\n")
	fmt.Fprintf(e.stdout, "Then turn the mesh on in config.yaml on every machine:\n  mesh:\n    enabled: true\n    listen: 0.0.0.0:7071\n    peers:\n      - {name: <other machine>, addr: <host>:7071}\n")
	return nil
}

func meshInvite(e env, clk clock.Clock, dir, name, out string) error {
	ca, err := transport.LoadCA(clk, dir)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("this machine holds no mesh CA: run herd mesh invite on the machine where you ran herd mesh init")
	}
	if err != nil {
		return err
	}
	id, err := ca.Issue(name)
	if err != nil {
		return err
	}
	if err := id.Save(out); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "Made a cert for %s in %s. It expires %s.\n", name, out, id.Expires().Format("2 Jan 2006"))
	fmt.Fprintf(e.stdout, "The folder holds %s's private key: copy it over something you trust, such as scp, then on %s run:\n  herd mesh join %s\nand delete the folder.\n", name, name, filepath.Base(out))
	return nil
}

func meshJoin(e env, dir, from string) error {
	id, err := transport.LoadIdentity(from)
	if err != nil {
		return fmt.Errorf("%s: %w", from, err)
	}
	if have, err := transport.LoadIdentity(dir); err == nil && have.Name() != id.Name() {
		return fmt.Errorf("this machine is already %s in the mesh; that cert is for %s", have.Name(), id.Name())
	}
	if err := id.Save(dir); err != nil {
		return err
	}
	fmt.Fprintf(e.stdout, "This machine is %s in the mesh. Its cert expires %s.\n", id.Name(), id.Expires().Format("2 Jan 2006"))
	return nil
}

func meshStatus(e env, dir string) error {
	cfg, err := config.Load(e.home)
	if err != nil {
		return err
	}
	on := "off"
	if cfg.Mesh.Enabled {
		on = "on"
	}
	tr := cfg.Mesh.Transport
	if tr == "" {
		tr = transport.NameMTLS
	}
	fmt.Fprintf(e.stdout, "Mesh: %s, over %s\n", on, tr)
	id, idErr := transport.LoadIdentity(dir)
	if idErr == nil {
		fmt.Fprintf(e.stdout, "This machine: %s (cert expires %s)\n", id.Name(), id.Expires().Format("2 Jan 2006"))
	} else if tr == transport.NameMTLS {
		fmt.Fprintln(e.stdout, "This machine has no mesh cert yet: run herd mesh init, or herd mesh join.")
	}
	if st, err := client(e).Mesh(context.Background()); err == nil {
		if idErr != nil {
			fmt.Fprintf(e.stdout, "This machine: %s\n", st.Name)
		}
		return meshLive(e, st)
	}
	if len(cfg.Mesh.Peers) == 0 {
		fmt.Fprintln(e.stdout, "Peers: none listed")
		return nil
	}
	names := make([]string, len(cfg.Mesh.Peers))
	for i, p := range cfg.Mesh.Peers {
		names[i] = p.Name + " (" + p.Addr + ")"
	}
	fmt.Fprintf(e.stdout, "Peers: %s\n", strings.Join(names, ", "))
	return nil
}

// meshLive shows what the running daemon says about each peer.
func meshLive(e env, st api.MeshStatus) error {
	if len(st.Peers) == 0 {
		fmt.Fprintln(e.stdout, "Peers: none listed")
	}
	for _, p := range st.Peers {
		line := "never synced"
		if !p.OKAt.IsZero() {
			line = "synced " + p.OKAt.Local().Format("2 Jan 15:04")
		}
		if p.Err != "" {
			line += "; last try failed: " + p.Err
		}
		fmt.Fprintf(e.stdout, "Peer %s (%s): %s\n", p.Name, p.Addr, line)
	}
	if st.Conflicts == 0 {
		fmt.Fprintln(e.stdout, "Conflicts: none")
	} else {
		fmt.Fprintf(e.stdout, "Conflicts: %d, see herd mesh conflicts\n", st.Conflicts)
	}
	return nil
}

func meshConflicts(e env) error {
	cs, err := client(e).Conflicts(context.Background())
	if err != nil {
		return err
	}
	if len(cs) == 0 {
		fmt.Fprintln(e.stdout, "No conflicts.")
		return nil
	}
	for _, c := range cs {
		fmt.Fprintf(e.stdout, "%s  %s\n  kept (the later edit):\n%s  set aside (from %s):\n%s\n",
			c.ShortID, c.Title, indent(c.Body), c.From, indent(c.Other))
	}
	fmt.Fprintln(e.stdout, "Settle one with: herd mesh resolve <ref> keep|other|--body-file <merged.md>")
	return nil
}

func meshResolve(e env, ref string, args []string) error {
	ctx := context.Background()
	c := client(e)
	var body string
	switch {
	case len(args) == 1 && (args[0] == "keep" || args[0] == "other"):
		cs, err := c.Conflicts(ctx)
		if err != nil {
			return err
		}
		it, err := c.Get(ctx, ref)
		if err != nil {
			return err
		}
		found := false
		for _, cf := range cs {
			if cf.ID.String() == it.ID {
				body, found = cf.Body, true
				if args[0] == "other" {
					body = cf.Other
				}
			}
		}
		if !found {
			return errors.New("no conflict on that item")
		}
	default:
		fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		file := fs.String("body-file", "", "the merged body")
		if err := fs.Parse(args); err != nil || *file == "" || fs.NArg() != 0 {
			return errUsage
		}
		data, err := os.ReadFile(*file) //nolint:gosec // a file the person named
		if err != nil {
			return err
		}
		body = string(data)
	}
	if err := c.Resolve(ctx, ref, body); err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, "Settled. Your other machines take it on their next sync.")
	return nil
}

func indent(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("    " + line + "\n")
	}
	return b.String()
}

func cmdDrift(e env, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	ws, err := client(e).Drift(context.Background())
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		_, err := fmt.Fprintln(e.stdout, "No repo is on more than one machine.")
		return err
	}
	_, err = io.WriteString(e.stdout, driftLines(ws))
	return err
}

// driftLines shows each repo found on several machines, and its copies.
func driftLines(ws []api.DriftWarning) string {
	var b strings.Builder
	for _, w := range ws {
		fmt.Fprintf(&b, "%s  %s\n", w.Name, w.Summary)
		width := 0
		for _, c := range w.Copies {
			width = max(width, len(c.Machine))
		}
		for _, c := range w.Copies {
			line := fmt.Sprintf("  %-*s  %s", width+1, c.Machine, c.Path)
			if c.Unpushed > 0 {
				line += fmt.Sprintf("  (%d unpushed)", c.Unpushed)
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}
