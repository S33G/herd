// Package multi joins Herd's home item folder with the .herd folders of
// watched repos into one store. Items written by you or a tool in a repo's
// .herd/plans or .herd/notes appear next to everything else, and edits go
// back to the file they came from. New items go to the home folder: Herd
// never creates a .herd folder, and never puts private or auto-recorded
// items in one.
package multi

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"sync"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
	"herd/internal/store/fsstore"
)

// Subfolders of a repo's .herd folder that hold items.
var Subfolders = []string{"plans", "notes"}

// Store is a contract.Store over the home folder and mounted repos.
type Store struct {
	ctx     context.Context
	primary *fsstore.Dir

	mu       sync.Mutex
	mounts   map[string][]*mount // repo root -> its item folders
	watchers map[chan contract.Change]struct{}
}

type mount struct {
	dir  *fsstore.Dir
	stop context.CancelFunc
}

// New returns a Store whose new items go to primary. Its watches end with
// ctx.
func New(ctx context.Context, primary *fsstore.Dir) *Store {
	s := &Store{ctx: ctx, primary: primary, mounts: map[string][]*mount{}, watchers: map[chan contract.Change]struct{}{}}
	s.forward(ctx, primary)
	return s
}

// forward passes a folder's changes on to the store's watchers.
func (s *Store) forward(ctx context.Context, d *fsstore.Dir) {
	ch, _ := d.Watch(ctx) // fsstore's Watch never fails
	go func() {
		for c := range ch {
			if c.Op == contract.ChangeRemove {
				// Gone from this folder but held by another: it moved.
				if h, ok := s.holder(c.ID); ok {
					if it, err := h.Get(ctx, c.ID); err == nil {
						c = contract.Change{Op: contract.ChangePut, ID: c.ID, Item: it}
					}
				}
			}
			s.notify(c)
		}
	}()
}

func (s *Store) notify(c contract.Change) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.watchers {
		select {
		case ch <- c:
		default:
		}
	}
}

// Sync mounts the .herd folders of the given repos, re-reads the ones
// already mounted (picking up edits such as a git pull), and unmounts
// repos no longer listed.
func (s *Store) Sync(repos []string) error {
	want := map[string]bool{}
	var errs []error
	for _, r := range repos {
		r = filepath.Clean(r)
		want[r] = true
		s.mu.Lock()
		ms, mounted := s.mounts[r]
		s.mu.Unlock()
		if mounted {
			for _, m := range ms {
				errs = append(errs, m.dir.Rescan())
			}
			s.mountNew(r, ms)
			continue
		}
		s.mountNew(r, nil)
	}
	s.mu.Lock()
	var gone []string
	for r := range s.mounts {
		if !want[r] {
			gone = append(gone, r)
		}
	}
	s.mu.Unlock()
	for _, r := range gone {
		s.unmount(r)
	}
	return errors.Join(errs...)
}

// mountNew mounts any of a repo's item folders that exist and aren't
// mounted yet. A folder made later, say by a git pull, is mounted then.
func (s *Store) mountNew(repo string, have []*mount) {
	for _, sub := range Subfolders {
		path := filepath.Join(repo, ".herd", sub)
		if hasRoot(have, path) {
			continue
		}
		d, err := fsstore.OpenExisting(path)
		if err != nil {
			continue
		}
		ctx, stop := context.WithCancel(s.ctx)
		s.forward(ctx, d)
		s.mu.Lock()
		s.mounts[repo] = append(s.mounts[repo], &mount{dir: d, stop: stop})
		s.mu.Unlock()
		items, _ := d.List(s.ctx, contract.Filter{})
		for _, it := range items {
			s.notify(contract.Change{Op: contract.ChangePut, ID: it.ID, Item: it})
		}
	}
}

func hasRoot(ms []*mount, root string) bool {
	for _, m := range ms {
		if m.dir.Root() == root {
			return true
		}
	}
	return false
}

func (s *Store) unmount(repo string) {
	s.mu.Lock()
	ms := s.mounts[repo]
	delete(s.mounts, repo)
	s.mu.Unlock()
	for _, m := range ms {
		m.stop()
		items, _ := m.dir.List(s.ctx, contract.Filter{})
		for _, it := range items {
			s.notify(contract.Change{Op: contract.ChangeRemove, ID: it.ID})
		}
	}
}

// dirs returns every folder, the home folder first.
func (s *Store) dirs() []*fsstore.Dir {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*fsstore.Dir{s.primary}
	repos := make([]string, 0, len(s.mounts))
	for r := range s.mounts {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	for _, r := range repos {
		for _, m := range s.mounts[r] {
			out = append(out, m.dir)
		}
	}
	return out
}

// holder returns the folder that has the item.
func (s *Store) holder(id ulid.ULID) (*fsstore.Dir, bool) {
	for _, d := range s.dirs() {
		if _, ok := d.Path(id); ok {
			return d, true
		}
	}
	return nil, false
}

// Describe implements contract.Store.
func (s *Store) Describe() contract.Info {
	info := s.primary.Describe()
	info.Description = "Your item folder plus the .herd folders of watched repos"
	return info
}

// Get implements contract.Store.
func (s *Store) Get(ctx context.Context, id ulid.ULID) (item.Item, error) {
	if d, ok := s.holder(id); ok {
		return d.Get(ctx, id)
	}
	return item.Item{}, contract.ErrNotFound
}

// Put implements contract.Store.
func (s *Store) Put(ctx context.Context, it item.Item) error {
	d, ok := s.holder(it.ID)
	if !ok {
		return s.primary.Put(ctx, it)
	}
	if d != s.primary && (it.Private || it.Origin == item.Auto) {
		// Move it out of the repo before it can be committed.
		if err := s.primary.Put(ctx, it); err != nil {
			return err
		}
		return d.Remove(ctx, it.ID)
	}
	return d.Put(ctx, it)
}

// MoveToRepo moves an item into a repo's .herd folder: tasks to plans,
// notes to notes. It reports false, and leaves the item where it is, when
// the repo has no such folder (Herd never makes one) or the item is
// private or auto-recorded.
func (s *Store) MoveToRepo(ctx context.Context, id ulid.ULID, repo string) (bool, error) {
	from, ok := s.holder(id)
	if !ok {
		return false, contract.ErrNotFound
	}
	it, err := from.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if it.Private || it.Origin == item.Auto {
		return false, nil
	}
	sub := "plans"
	if it.Type == item.Note {
		sub = "notes"
	}
	want := filepath.Join(filepath.Clean(repo), ".herd", sub)
	var to *fsstore.Dir
	s.mu.Lock()
	for _, m := range s.mounts[filepath.Clean(repo)] {
		if m.dir.Root() == want {
			to = m.dir
		}
	}
	s.mu.Unlock()
	if to == nil || to == from {
		return false, nil
	}
	if err := to.Put(ctx, it); err != nil {
		return false, err
	}
	return true, from.Remove(ctx, id)
}

// Remove implements contract.Store.
func (s *Store) Remove(ctx context.Context, id ulid.ULID) error {
	if d, ok := s.holder(id); ok {
		return d.Remove(ctx, id)
	}
	return contract.ErrNotFound
}

// List implements contract.Store. An ID found in two folders is listed
// once, from the home folder first.
func (s *Store) List(ctx context.Context, f contract.Filter) ([]item.Item, error) {
	seen := map[ulid.ULID]bool{}
	var out []item.Item
	for _, d := range s.dirs() {
		items, err := d.List(ctx, f)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if !seen[it.ID] {
				seen[it.ID] = true
				out = append(out, it)
			}
		}
	}
	return out, nil
}

// Watch implements contract.Store.
func (s *Store) Watch(ctx context.Context) (<-chan contract.Change, error) {
	ch := make(chan contract.Change, 256)
	s.mu.Lock()
	s.watchers[ch] = struct{}{}
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.mu.Lock()
		delete(s.watchers, ch)
		close(ch)
		s.mu.Unlock()
	}()
	return ch, nil
}

// Path returns the file an item lives in.
func (s *Store) Path(id ulid.ULID) (string, bool) {
	if d, ok := s.holder(id); ok {
		return d.Path(id)
	}
	return "", false
}

// RepoOf returns the repo whose .herd folder holds the item, or "".
func (s *Store) RepoOf(id ulid.ULID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for r, ms := range s.mounts {
		for _, m := range ms {
			if _, ok := m.dir.Path(id); ok {
				return r
			}
		}
	}
	return ""
}

// Repos returns the repos with a mounted .herd folder.
func (s *Store) Repos() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.mounts))
	for r := range s.mounts {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// IsOwnWrite reports whether a file holds exactly what Herd last wrote.
func (s *Store) IsOwnWrite(path string) bool {
	for _, d := range s.dirs() {
		if rel, err := filepath.Rel(d.Root(), path); err == nil && filepath.Dir(rel) == "." {
			return d.IsOwnWrite(path)
		}
	}
	return false
}

// Problems returns files in any folder that couldn't be read.
func (s *Store) Problems() map[string]error {
	out := map[string]error{}
	for _, d := range s.dirs() {
		for k, v := range d.Problems() {
			out[k] = v
		}
	}
	return out
}

// Rescan re-reads every folder.
func (s *Store) Rescan() error {
	var errs []error
	for _, d := range s.dirs() {
		errs = append(errs, d.Rescan())
	}
	return errors.Join(errs...)
}
