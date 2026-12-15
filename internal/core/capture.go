package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"herd/internal/item"
	"herd/internal/lifecycle"
)

// ModuleOffError is returned when an optional module that is switched off
// is asked for.
type ModuleOffError struct {
	Module string // what people call it
	Key    string // its switch under modules: in config.yaml
}

func (e *ModuleOffError) Error() string {
	key := e.Key
	if !strings.Contains(key, ".") {
		key = "modules." + key
	}
	return fmt.Sprintf("%s is off: set %s: true in config.yaml", e.Module, key)
}

func (c *Core) needCapture() error {
	if !c.RuntimeConfig().QuickCapture {
		return &ModuleOffError{Module: "quick capture", Key: "quick_capture"}
	}
	return nil
}

// Capture saves a half-thought as a note with no parent, so it lands in
// the inbox. The first line is the title and the rest the body.
func (c *Core) Capture(ctx context.Context, text string) (item.Item, error) {
	if err := c.needCapture(); err != nil {
		return item.Item{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return item.Item{}, errors.New("nothing to capture")
	}
	title, body, _ := strings.Cut(text, "\n")
	return c.Add(ctx, AddRequest{Type: item.Note, Title: title, Body: strings.TrimSpace(body)})
}

// Promote turns a captured note into a task, keeping its ID.
func (c *Core) Promote(ctx context.Context, ref string) (item.Item, error) {
	if err := c.needCapture(); err != nil {
		return item.Item{}, err
	}
	return c.Update(ctx, ref, func(it *item.Item) error {
		if it.Type != item.Note {
			return fmt.Errorf("%s is already a %s", it.ShortID(), it.Type)
		}
		it.Type, it.State = item.Task, lifecycle.Captured
		return nil
	})
}

// File puts a captured note under a parent: a task, a folder or a file.
func (c *Core) File(ctx context.Context, ref, parent string) (item.Item, error) {
	if err := c.needCapture(); err != nil {
		return item.Item{}, err
	}
	p, err := c.resolveParent(ctx, parent)
	if err != nil {
		return item.Item{}, err
	}
	if p == "" {
		return item.Item{}, errors.New("file it under what?")
	}
	return c.Update(ctx, ref, func(it *item.Item) error {
		if it.Type != item.Note {
			return fmt.Errorf("%s is a %s; only notes are filed", it.ShortID(), it.Type)
		}
		it.Parent = p
		return nil
	})
}

// Clear deletes a note you no longer need. Tasks are dropped, not
// cleared, so their history stays.
func (c *Core) Clear(ctx context.Context, ref string) error {
	if err := c.needCapture(); err != nil {
		return err
	}
	it, err := c.Get(ctx, ref)
	if err != nil {
		return err
	}
	if it.Type != item.Note {
		return fmt.Errorf("%s is a task: drop it instead, saying why", it.ShortID())
	}
	c.mu.Lock()
	if err := c.store.Remove(ctx, it.ID); err != nil {
		c.mu.Unlock()
		return err
	}
	err = c.index.Delete(ctx, it.ID)
	c.mu.Unlock()
	if err == nil {
		c.subs.publish(Event{Kind: ItemRemoved, ID: it.ID})
	}
	return err
}
