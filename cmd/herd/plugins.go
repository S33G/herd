package main

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"herd/internal/config"
	"herd/internal/contract"
	"herd/internal/plugin"
)

func cmdPlugins(e env, args []string) error {
	cfg, err := config.Load(e.home)
	if err != nil {
		return err
	}
	found, err := plugin.Discover(cfg.Plugins.Dir)
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		if len(found) == 0 {
			fmt.Fprintf(e.stdout, "No plugins in %s\n", cfg.Plugins.Dir)
			return nil
		}
		tw := tabwriter.NewWriter(e.stdout, 0, 0, 2, ' ', 0)
		for _, c := range found {
			st, why := plugin.Check(c, cfg.Plugins.Enabled)
			fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Name, st, why)
		}
		return tw.Flush()
	case len(args) == 2 && args[0] == "describe":
		for _, c := range found {
			if c.Name == args[1] {
				return describePlugin(e, c, cfg.Plugins.Enabled)
			}
		}
		return fmt.Errorf("no plugin %q in %s", args[1], cfg.Plugins.Dir)
	default:
		return errUsage
	}
}

// describePlugin starts the binary only because the user asked to see
// what it says it is.
func describePlugin(e env, c plugin.Candidate, enabled map[string]string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var info contract.Info
	var lastErr error
	for _, k := range []contract.Kind{contract.KindSource, contract.KindSink, contract.KindHandoff, contract.KindNudge, contract.KindStorage} {
		p, err := plugin.Load(ctx, c.Path, k, e.stderr)
		if err != nil {
			lastErr = err
			continue
		}
		info = p.Info()
		_ = p.Close()
		break
	}
	if info.Name == "" {
		return fmt.Errorf("%s didn't answer as a plugin: %w", c.Name, lastErr)
	}
	vs := make([]string, len(info.Versions))
	for i, v := range info.Versions {
		vs[i] = fmt.Sprint(v)
	}
	st, _ := plugin.Check(c, enabled)
	fmt.Fprintf(e.stdout, "name: %s\nkind: %s\nversions: %s\ncapabilities: %s\ndescription: %s\nstatus: %s\nsha256: %s\n",
		info.Name, info.Kind, strings.Join(vs, ", "), strings.Join(info.Capabilities, ", "), info.Description, st, c.SHA256)
	if st != plugin.Enabled {
		fmt.Fprintf(e.stdout, "\nTo enable it, add to config.yaml:\n  plugins:\n    enabled:\n      %s: sha256:%s\n", c.Name, c.SHA256)
	}
	return nil
}
