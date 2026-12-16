package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"herd/internal/autorecord"
	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/state"
)

// Reported is what came of a tool's report.
type Reported struct {
	Item    item.Item
	Created bool // a new item, rather than an update to the tool's own
	// Kept is true when a person had changed the tool's item since it last
	// reported: their version stays, and the tool's update became a note
	// under it.
	Kept bool
	// Matched is true when a task was already open on the plan's repo and
	// branch: the plan became the tool's note under it, not a second task.
	Matched bool
}

// draft is the item a report asks for.
type draft struct {
	origin       item.Origin
	autoKey      string // set for plans Herd noticed; a dismissed one stays dismissed
	typ          item.Type
	title, body  string
	parent       string
	repo, branch string
	url          string
	state        lifecycle.State // a new task's state; Planned when empty
	quiet        bool            // not counted as the tool's work
}

func (c *Core) needMCP() error {
	if !c.RuntimeConfig().MCP {
		return &ModuleOffError{Module: "MCP server", Key: "mcp"}
	}
	return nil
}

// Report takes a plan (contract.EventPlan) or a note (contract.EventItem)
// from a tool. The item is authored "tool:<name>". A tool's later report
// with the same key (its Session), or the same title when it gives none,
// updates its own item. Herd never changes an item a person wrote, nor one
// a person has edited since the tool last reported.
func (c *Core) Report(ctx context.Context, ev contract.Event) (Reported, error) {
	if err := c.needMCP(); err != nil {
		return Reported{}, err
	}
	return c.report(ctx, ev, item.Manual)
}

// notice records a plan Herd found in a tool's own files: an
// auto-recorded task, to keep or dismiss like the others.
func (c *Core) notice(ctx context.Context, ev contract.Event) (Recorded, error) {
	r, err := c.report(ctx, ev, item.Auto)
	if err != nil || r.Item.ID.IsZero() {
		return Recorded{}, err
	}
	return Recorded{Item: &r.Item, Auto: true}, nil
}

func (c *Core) report(ctx context.Context, ev contract.Event, origin item.Origin) (Reported, error) {
	tool := toolName(ev.Tool)
	if tool == "" {
		return Reported{}, errors.New("which tool is reporting? give its name, in letters and digits")
	}
	text := strings.TrimSpace(ev.Text)
	title := strings.TrimSpace(ev.Title)
	d := draft{origin: origin, repo: ev.Repo, branch: ev.Branch}
	switch ev.Kind {
	case contract.EventPlan:
		if title == "" {
			return Reported{}, errors.New("a plan needs a title")
		}
		d.typ, d.title, d.body = item.Task, title, planBody(text)
	case contract.EventItem:
		if text == "" {
			return Reported{}, errors.New("a note needs some text")
		}
		if title == "" {
			title, _, _ = strings.Cut(text, "\n")
		}
		d.typ, d.title, d.body = item.Note, strings.TrimSpace(title), text+"\n"
	default:
		return Reported{}, fmt.Errorf("a tool reports a plan or a note, not %q", ev.Kind)
	}
	if ev.ItemID != "" {
		parent, err := c.Get(ctx, ev.ItemID)
		if err != nil {
			return Reported{}, err
		}
		d.parent = parent.ID.String()
	}
	key := ev.Session
	if key == "" {
		key = "title:" + strings.ToLower(d.title)
	}
	key = string(ev.Kind) + "|" + key
	if origin == item.Auto {
		d.autoKey = "plan|" + tool + "|" + key
	}
	return c.upsert(ctx, tool, key, d)
}

// upsert writes a tool's report into the item it reported before, or a
// new one.
func (c *Core) upsert(ctx context.Context, tool, key string, d draft) (Reported, error) {
	author := "tool:" + tool
	prev, ok, err := c.state.ToolReport(ctx, tool, key)
	if err != nil {
		return Reported{}, err
	}
	if ok {
		it, err := c.Get(ctx, prev.Item)
		switch {
		case errors.Is(err, contract.ErrNotFound):
			// Deleted since; start again.
		case err != nil:
			return Reported{}, err
		case it.Author != author:
			// Not the tool's any more; start again.
		case reportSum(it) != prev.Sum:
			r, err := c.upsert(ctx, tool, key+"|update", draft{
				typ: item.Note, title: tool + "'s update to " + it.Title, body: d.body, parent: it.ID.String(), quiet: d.quiet,
			})
			r.Kept = true
			return r, err
		default:
			it, err = c.Update(ctx, it.ID.String(), func(i *item.Item) error {
				i.Title, i.Body = d.title, d.body
				fillLink(i, "repo", d.repo)
				fillLink(i, "branch", d.branch)
				fillLink(i, "url", d.url)
				return nil
			})
			if err != nil {
				return Reported{}, err
			}
			return Reported{Item: it}, c.remember(ctx, tool, key, it, d.quiet)
		}
	}
	if d.autoKey != "" {
		if known, err := c.state.AutoKnown(ctx, d.autoKey); err != nil || known {
			return Reported{}, err // recorded before and since dismissed or deleted
		}
	}
	matched := false
	if d.typ == item.Task && d.parent == "" {
		owner, ok, err := c.branchOwner(ctx, author, d.repo, d.branch)
		if err != nil {
			return Reported{}, err
		}
		if ok {
			// Match before creating: the plan is the tool's note under the
			// task already there, which stays exactly as its author left it.
			d.typ, d.parent, d.origin, matched = item.Note, owner.ID.String(), item.Manual, true
		}
	}
	var fresh item.Item
	fillLink(&fresh, "repo", d.repo)
	fillLink(&fresh, "branch", d.branch)
	fillLink(&fresh, "url", d.url)
	it, err := c.Add(ctx, AddRequest{Type: d.typ, Title: d.title, Body: d.body, Parent: d.parent, Links: fresh.Links, Origin: d.origin})
	if err != nil {
		return Reported{}, err
	}
	if it, err = c.Update(ctx, it.ID.String(), func(i *item.Item) error {
		i.Author = author
		if i.Type == item.Task {
			i.State = lifecycle.Planned
			if d.state != "" {
				i.State = d.state
			}
		}
		return nil
	}); err != nil {
		return Reported{}, err
	}
	if d.autoKey != "" {
		// Known from now on, so it stays gone once deleted or dismissed.
		if err := c.state.AddAutoRecord(ctx, d.autoKey, it.ID.String(), c.clock.Now()); err != nil {
			return Reported{}, err
		}
		if !matched {
			c.subs.publish(Event{Kind: AutoRecorded, ID: it.ID, Item: it})
		}
	}
	return Reported{Item: it, Created: true, Matched: matched}, c.remember(ctx, tool, key, it, d.quiet)
}

// branchOwner finds the open task, not authored by the reporting tool,
// already linked to repo and branch. A shared branch such as main belongs
// to no one task.
func (c *Core) branchOwner(ctx context.Context, author, repo, branch string) (item.Item, bool, error) {
	if repo == "" || branch == "" || autorecord.MainBranch(branch) {
		return item.Item{}, false, nil
	}
	tasks, err := c.store.List(ctx, contract.Filter{Type: item.Task})
	if err != nil {
		return item.Item{}, false, err
	}
	for _, t := range tasks {
		if t.Author == author || t.State.Column() == lifecycle.DoneColumn || t.Links["branch"] != branch {
			continue
		}
		if r := c.repoOf(t); r != "" && filepath.Clean(r) == filepath.Clean(repo) {
			return t, true, nil
		}
	}
	return item.Item{}, false, nil
}

// remember records what Herd wrote for a tool, and logs it as the tool's
// work unless quiet.
func (c *Core) remember(ctx context.Context, tool, key string, it item.Item, quiet bool) error {
	at := c.clock.Now()
	if err := c.state.SetToolReport(ctx, state.Report{Tool: tool, Key: key, Item: it.ID.String(), Sum: reportSum(it), At: at}); err != nil {
		return err
	}
	if quiet {
		return nil
	}
	return c.state.LogWork(ctx, state.Work{At: at, Item: it.ID.String(), Kind: string(it.Type), Tool: tool})
}

func fillLink(it *item.Item, key, value string) {
	if value == "" || it.Links[key] != "" {
		return
	}
	if it.Links == nil {
		it.Links = map[string]string{}
	}
	it.Links[key] = value
}

// reportSum is a checksum of what a person might edit.
func reportSum(it item.Item) string {
	h := sha256.Sum256([]byte(it.Title + "\n" + it.Body))
	return hex.EncodeToString(h[:])
}

// planBody makes sure the text reads as a plan.
func planBody(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "## Plan" {
			return text + "\n"
		}
	}
	return "## Plan\n\n" + text + "\n"
}

// toolName turns a tool's name into a short lower-case word, or "" if
// nothing usable is left.
func toolName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-_.")
}
