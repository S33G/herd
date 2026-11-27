// Package fsstore keeps items as plain Markdown files in one folder, such
// as ~/.herd/items or a repo's .herd/plans. It implements contract.Store.
//
// Files are the source of truth. Writes are atomic (temp file, then
// rename). Edits made outside Herd, by hand or by git pull, are picked up
// by Rescan.
package fsstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/item"
)

// Dir is a Store backed by one folder of item files.
type Dir struct {
	root string

	mu       sync.Mutex
	items    map[ulid.ULID]item.Item
	paths    map[ulid.ULID]string
	sums     map[string][32]byte // path -> content hash, for change detection
	own      map[string][32]byte // path -> hash of what Herd last wrote
	problems map[string]error
	watchers map[chan contract.Change]struct{}
}

// Open reads every item file in root, creating root if needed.
func Open(root string) (*Dir, error) {
	if err := os.MkdirAll(root, 0o755); err != nil { //nolint:gosec // item folders are meant to be readable and committed
		return nil, fmt.Errorf("create %s: %w", root, err)
	}
	d := &Dir{
		root:     root,
		items:    map[ulid.ULID]item.Item{},
		paths:    map[ulid.ULID]string{},
		sums:     map[string][32]byte{},
		own:      map[string][32]byte{},
		problems: map[string]error{},
		watchers: map[chan contract.Change]struct{}{},
	}
	if err := d.Rescan(); err != nil {
		return nil, err
	}
	return d, nil
}

// OpenExisting is Open for a folder Herd must not create, such as a
// repo's .herd/plans. It fails if the folder isn't there.
func OpenExisting(root string) (*Dir, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	return Open(root)
}

// Root returns the folder.
func (d *Dir) Root() string { return d.root }

// Describe implements contract.Store.
func (d *Dir) Describe() contract.Info {
	return contract.Info{Name: "files", Kind: contract.KindStorage, Versions: []int{1}, Description: "Markdown files in " + d.root}
}

// Get implements contract.Store.
func (d *Dir) Get(_ context.Context, id ulid.ULID) (item.Item, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	it, ok := d.items[id]
	if !ok {
		return item.Item{}, contract.ErrNotFound
	}
	return it.Clone(), nil
}

// Path returns the file an item lives in.
func (d *Dir) Path(id ulid.ULID) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.paths[id]
	return p, ok
}

// Put implements contract.Store.
func (d *Dir) Put(_ context.Context, it item.Item) error {
	data, err := item.Marshal(it)
	if err != nil {
		return err
	}
	path := filepath.Join(d.root, it.FileName())

	d.mu.Lock()
	defer d.mu.Unlock()
	if err := writeAtomic(path, data); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if old, ok := d.paths[it.ID]; ok && old != path {
		if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove old file: %w", err)
		}
		delete(d.sums, old)
	}
	d.items[it.ID], d.paths[it.ID], d.sums[path], d.own[path] = it.Clone(), path, sum, sum
	d.notify(contract.Change{Op: contract.ChangePut, ID: it.ID, Item: it})
	return nil
}

// Remove implements contract.Store.
func (d *Dir) Remove(_ context.Context, id ulid.ULID) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if path, ok := d.paths[id]; ok {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		delete(d.sums, path)
		delete(d.own, path)
	}
	delete(d.items, id)
	delete(d.paths, id)
	d.notify(contract.Change{Op: contract.ChangeRemove, ID: id})
	return nil
}

// List implements contract.Store. Results are in ID order, which is
// creation order.
func (d *Dir) List(_ context.Context, f contract.Filter) ([]item.Item, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []item.Item
	for _, it := range d.items {
		if f.Match(it) {
			out = append(out, it.Clone())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID.Compare(out[j].ID) < 0 })
	return out, nil
}

// Watch implements contract.Store.
func (d *Dir) Watch(ctx context.Context) (<-chan contract.Change, error) {
	ch := make(chan contract.Change, 256)
	d.mu.Lock()
	d.watchers[ch] = struct{}{}
	d.mu.Unlock()
	go func() {
		<-ctx.Done()
		d.mu.Lock()
		delete(d.watchers, ch)
		close(ch)
		d.mu.Unlock()
	}()
	return ch, nil
}

// IsOwnWrite reports whether the file at path holds exactly what Herd last
// wrote there. File watchers use it so Herd never reacts to itself.
func (d *Dir) IsOwnWrite(path string) bool {
	d.mu.Lock()
	want, ok := d.own[path]
	d.mu.Unlock()
	if !ok {
		return false
	}
	data, err := os.ReadFile(path) //nolint:gosec // path is inside the store
	return err == nil && sha256.Sum256(data) == want
}

// Problems returns files that couldn't be read, keyed by path.
func (d *Dir) Problems() map[string]error {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]error, len(d.problems))
	for k, v := range d.problems {
		out[k] = v
	}
	return out
}

// Rescan re-reads the folder and reports any files that were added,
// changed or removed outside Herd. A folder that has gone, say after a git
// checkout, reads as empty and is not recreated.
func (d *Dir) Rescan() error {
	entries, err := os.ReadDir(d.root)
	if errors.Is(err, fs.ErrNotExist) {
		entries, err = nil, nil // the folder went away: so did its items
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", d.root, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	present := map[string]bool{}
	byPath := map[string]ulid.ULID{}
	for id, p := range d.paths {
		byPath[p] = id
	}
	d.problems = map[string]error{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(d.root, name)
		present[path] = true
		data, err := os.ReadFile(path) //nolint:gosec // path is inside the store
		if err != nil {
			d.problems[path] = err
			continue
		}
		sum := sha256.Sum256(data)
		if old, ok := d.sums[path]; ok && old == sum {
			continue
		}
		it, err := item.Parse(data)
		if err != nil {
			d.problems[path] = err
			continue
		}
		if it.ID == (ulid.ULID{}) {
			d.problems[path] = errors.New("no id")
			continue
		}
		if other, ok := d.paths[it.ID]; ok && other != path && fileExists(other) {
			d.problems[path] = fmt.Errorf("same id as %s", filepath.Base(other))
			continue
		}
		if oldID, ok := byPath[path]; ok && oldID != it.ID {
			delete(d.items, oldID)
			delete(d.paths, oldID)
		}
		d.items[it.ID], d.paths[it.ID], d.sums[path] = it, path, sum
		d.notify(contract.Change{Op: contract.ChangePut, ID: it.ID, Item: it})
	}
	for id, p := range d.paths {
		if !present[p] {
			delete(d.items, id)
			delete(d.paths, id)
			delete(d.sums, p)
			delete(d.own, p)
			d.notify(contract.Change{Op: contract.ChangeRemove, ID: id})
		}
	}
	return nil
}

func (d *Dir) notify(c contract.Change) {
	for ch := range d.watchers {
		select {
		case ch <- c:
		default:
		}
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".herd-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close() //nolint:errcheck,gosec // already failing
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil { //nolint:gosec // plan files are meant to be read and committed
		return err
	}
	return os.Rename(tmp.Name(), path)
}
