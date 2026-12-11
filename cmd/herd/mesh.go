package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	if id, err := transport.LoadIdentity(dir); err == nil {
		fmt.Fprintf(e.stdout, "This machine: %s (cert expires %s)\n", id.Name(), id.Expires().Format("2 Jan 2006"))
	} else if tr == transport.NameMTLS {
		fmt.Fprintln(e.stdout, "This machine has no mesh cert yet: run herd mesh init, or herd mesh join.")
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
