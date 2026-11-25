// Package item is Herd's one file format for tasks, plans and notes.
//
// Every item is a Markdown file with YAML front matter. Known fields are
// parsed into Item; unknown fields, and comments on known fields, are kept
// and written back, so a file another tool or a human edited survives a
// round trip through Herd. See "The shared item format" in HERD-PLAN.md.
package item

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"
	"go.yaml.in/yaml/v3"

	"herd/internal/clock"
	"herd/internal/lifecycle"
)

// Type is the kind of item.
type Type string

// Item types. A plan is a task with a written plan, not a separate type.
const (
	Task Type = "task"
	Note Type = "note"
)

// Origin says who created an item.
type Origin string

// Origins.
const (
	Manual Origin = "manual"
	Auto   Origin = "auto"
)

// Item is a task or a note.
type Item struct {
	ID           ulid.ULID
	Type         Type
	Title        string
	State        lifecycle.State // tasks only
	Spaces       []string
	Parent       string            // a directory, a file, or another item's id
	Links        map[string]string // repo, branch, worktree, and any others
	Origin       Origin
	Author       string // "you", or "tool:<name>"
	Created      time.Time
	Updated      time.Time
	Breadcrumb   string
	DoingTimeout Duration
	Timebox      Duration
	ParkUntil    time.Time // date only; parked tasks only
	DropReason   string
	Tags         []string
	Private      bool
	PlanSource   string // a plan written in another tool
	Pinned       bool

	// Body is the Markdown after the front matter, kept exactly.
	Body string

	extra    []extraField
	comments map[string]comments
	docHead  string
	docFoot  string
}

// New makes a fresh item with a new ID, created now. Tasks start Captured.
// entropy supplies the random part of the ID; use crypto/rand.Reader.
func New(c clock.Clock, entropy io.Reader, typ Type, title string) (Item, error) {
	now := c.Now().UTC().Truncate(time.Second)
	id, err := ulid.New(ulid.Timestamp(now), entropy)
	if err != nil {
		return Item{}, fmt.Errorf("new item id: %w", err)
	}
	it := Item{
		ID:      id,
		Type:    typ,
		Title:   title,
		Origin:  Manual,
		Author:  "you",
		Created: now,
		Updated: now,
	}
	if typ == Task {
		it.State = lifecycle.Captured
	}
	return it, nil
}

// ExtraKeys returns the names of front-matter fields Herd doesn't know, in
// file order. They are kept and written back unchanged.
func (it Item) ExtraKeys() []string {
	keys := make([]string, len(it.extra))
	for i, f := range it.extra {
		keys[i] = f.key
	}
	return keys
}

// IsPlan reports whether a task has a written plan: a "## Plan" section in
// its body, or a link to a plan written in another tool.
func (it Item) IsPlan() bool {
	if it.PlanSource != "" {
		return true
	}
	for _, line := range strings.Split(it.Body, "\n") {
		if strings.TrimSpace(line) == "## Plan" {
			return true
		}
	}
	return false
}

// Validate checks the rules a well-formed item follows. Parse accepts items
// that break them, so a hand-edited file can still be read and fixed.
func (it Item) Validate() error {
	var errs []error
	if it.ID == (ulid.ULID{}) {
		errs = append(errs, errors.New("missing id"))
	}
	switch it.Type {
	case Task:
		if _, err := lifecycle.ParseState(string(it.State)); err != nil {
			errs = append(errs, fmt.Errorf("task needs a valid state: %w", err))
		}
	case Note:
		if it.State != "" {
			errs = append(errs, errors.New("notes have no state"))
		}
	default:
		errs = append(errs, fmt.Errorf("unknown type %q", it.Type))
	}
	switch it.Origin {
	case "", Manual, Auto:
	default:
		errs = append(errs, fmt.Errorf("unknown origin %q", it.Origin))
	}
	if !it.ParkUntil.IsZero() && it.State != lifecycle.Parked {
		errs = append(errs, errors.New("park_until is only for parked tasks"))
	}
	if !it.Created.IsZero() && !it.Updated.IsZero() && it.Updated.Before(it.Created) {
		errs = append(errs, errors.New("updated is before created"))
	}
	return errors.Join(errs...)
}

const (
	shortIDLen = 4
	maxSlugLen = 60
)

// ShortID is the last few characters of the ID, lower case. Used in file
// names and branch names.
func (it Item) ShortID() string {
	s := it.ID.String()
	return strings.ToLower(s[len(s)-shortIDLen:])
}

// FileName is the item's file name: <slug>--<short id>.md.
func (it Item) FileName() string {
	return Slug(it.Title) + "--" + it.ShortID() + ".md"
}

// Slug turns a title into a safe, readable file-name part. Letters and
// digits in any script are kept; everything else becomes a single dash.
func Slug(title string) string {
	var r []rune
	dash := false
	for _, c := range strings.ToLower(title) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			r = append(r, c)
			dash = false
		} else if !dash && len(r) > 0 {
			r = append(r, '-')
			dash = true
		}
	}
	if len(r) > maxSlugLen {
		next := r[maxSlugLen]
		r = r[:maxSlugLen]
		if next != '-' {
			for i := len(r) - 1; i > 0; i-- {
				if r[i] == '-' {
					r = r[:i]
					break
				}
			}
		}
	}
	s := strings.Trim(string(r), "-")
	if s == "" {
		return "untitled"
	}
	return s
}

// Clone returns a copy that shares no slices, maps or parsed YAML with it,
// so changing one never changes the other.
func (it Item) Clone() Item {
	c := it
	c.Spaces = slices.Clone(it.Spaces)
	c.Tags = slices.Clone(it.Tags)
	c.Links = maps.Clone(it.Links)
	c.comments = maps.Clone(it.comments)
	if it.extra != nil {
		c.extra = make([]extraField, len(it.extra))
		for i, f := range it.extra {
			c.extra[i] = extraField{key: f.key, keyN: copyNode(f.keyN), value: copyNode(f.value)}
		}
	}
	return c
}

func copyNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	c := *n
	if n.Content != nil {
		c.Content = make([]*yaml.Node, len(n.Content))
		for i, k := range n.Content {
			c.Content[i] = copyNode(k)
		}
	}
	c.Alias = copyNode(n.Alias)
	return &c
}
