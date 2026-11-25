package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"herd/internal/item"
)

// ErrWrittenByYou is returned when a tool tries to change words a person
// wrote. Tools may add links to such items, never rewrite them.
var ErrWrittenByYou = errors.New("written by you, so tools can't change it")

// EditRequest changes an item. Nil fields are left alone. A link with an
// empty value is removed.
type EditRequest struct {
	By           string // "you" (the default) or "tool:<name>"
	Title        *string
	Body         *string
	Spaces       *[]string
	Tags         *[]string
	Parent       *string
	Links        map[string]string
	DoingTimeout *string // a duration such as "4h" or "2d"; "" clears it
	Timebox      *string
	ParkUntil    *string // a date, YYYY-MM-DD; "" clears it
	Pinned       *bool
	Breadcrumb   *string
}

func (r EditRequest) byTool() bool { return r.By != "" && r.By != "you" }

func (r EditRequest) rewrites() bool {
	return r.Title != nil || r.Body != nil || r.Spaces != nil || r.Tags != nil || r.Parent != nil
}

// Edit applies r to an item.
func (c *Core) Edit(ctx context.Context, ref string, r EditRequest) (item.Item, error) {
	var parent string
	if r.Parent != nil {
		p, err := c.resolveParent(ctx, strings.TrimSpace(*r.Parent))
		if err != nil {
			return item.Item{}, err
		}
		parent = p
	}
	return c.Update(ctx, ref, func(it *item.Item) error {
		if r.byTool() && it.Origin != item.Auto && r.rewrites() {
			return fmt.Errorf("%q: %w", it.Title, ErrWrittenByYou)
		}
		if r.Title != nil {
			t := strings.TrimSpace(*r.Title)
			if t == "" {
				return errors.New("a title is required")
			}
			it.Title = t
		}
		if r.Body != nil {
			it.Body = *r.Body
		}
		if r.Spaces != nil {
			it.Spaces = *r.Spaces
		}
		if r.Tags != nil {
			it.Tags = *r.Tags
		}
		if r.Parent != nil {
			it.Parent = parent
		}
		for k, v := range r.Links {
			if it.Links == nil {
				it.Links = map[string]string{}
			}
			if v == "" {
				delete(it.Links, k)
			} else {
				it.Links[k] = v
			}
		}
		if err := setDuration(&it.DoingTimeout, r.DoingTimeout, "doing_timeout"); err != nil {
			return err
		}
		if err := setDuration(&it.Timebox, r.Timebox, "timebox"); err != nil {
			return err
		}
		if r.ParkUntil != nil {
			if *r.ParkUntil == "" {
				it.ParkUntil = time.Time{}
			} else {
				d, err := time.Parse(time.DateOnly, *r.ParkUntil)
				if err != nil {
					return fmt.Errorf("park_until: %w", err)
				}
				it.ParkUntil = d
			}
		}
		if r.Pinned != nil {
			it.Pinned = *r.Pinned
		}
		if r.Breadcrumb != nil {
			it.Breadcrumb = *r.Breadcrumb
		}
		return nil
	})
}

func setDuration(dst *item.Duration, v *string, name string) error {
	if v == nil {
		return nil
	}
	if *v == "" {
		*dst = 0
		return nil
	}
	d, err := item.ParseDuration(*v)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	*dst = d
	return nil
}
