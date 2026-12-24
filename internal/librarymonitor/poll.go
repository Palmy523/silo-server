package librarymonitor

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Silo-Server/silo-server/internal/fspath"
)

// BackendPoll is the status name of the polling backend.
const BackendPoll = "poll"

// DefaultPollInterval is how often a polled library is listed. A new or
// replaced file is scanned after it stays the same size across two checks,
// so a copy that is still growing is not scanned.
const DefaultPollInterval = time.Minute

// pollStableSkew is how far two modification times may differ and still
// count as the same file. Network mounts often jitter mtime by about a
// second between identical listings.
const pollStableSkew = 2 * time.Second

// pollNote is the status detail for a folder watched by listing it.
func pollNote(fsName string) string {
	return fmt.Sprintf("%s does not report file changes, so Silo checks this folder about once a minute.", fsName)
}

// pollEntry is one file or directory in a root's last listing.
type pollEntry struct {
	isDir bool
	size  int64
	mtime time.Time
	// reported: the monitor has already been told about this version.
	// The first listing reports nothing. A later listing reports a file
	// only after its size and mtime match the previous listing, and reports
	// a deletion only for something it had already reported.
	reported bool
}

// pollSnap is one listing of a root.
type pollSnap struct {
	entries map[string]pollEntry
	// incomplete directories could not be listed. Their previous children
	// stay in the snapshot, so a transient error is not a deletion.
	incomplete map[string]struct{}
}

// pollRoot is one library folder the poll backend lists.
type pollRoot struct {
	gen     uint64
	entries map[string]pollEntry
	dirs    int
}

// pollBackend lists library folders on an interval and emits the same events
// the inotify backend emits. It is for filesystems that never deliver
// inotify events (9p, including the WSL mount Docker Desktop bind-mounts
// into this container). A listing that stalls blocks only this backend.
type pollBackend struct {
	log      *slog.Logger
	interval time.Duration
	events   chan Event
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	once     sync.Once

	mu      sync.Mutex
	closed  bool
	roots   map[string]*pollRoot
	polling bool
}

func newPollBackend(log *slog.Logger, interval time.Duration) *pollBackend {
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &pollBackend{
		log:      log,
		interval: interval,
		events:   make(chan Event, 1024),
		ctx:      ctx,
		cancel:   cancel,
		done:     make(chan struct{}),
		roots:    make(map[string]*pollRoot),
	}
	go b.loop()
	return b
}

func (b *pollBackend) Name() string { return BackendPoll }

func (b *pollBackend) Events() <-chan Event { return b.events }

func (b *pollBackend) Close() error {
	b.once.Do(func() {
		b.cancel()
		<-b.done
		close(b.events)
	})
	return nil
}

func (b *pollBackend) loop() {
	defer close(b.done)
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			b.pollOnce()
		}
	}
}

func (b *pollBackend) Directories(root string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rs := b.roots[root]; rs != nil {
		return rs.dirs
	}
	return 0
}

// AddRoot lists root and remembers it. The listing queues no scans: files
// that were already there are the nightly scan's job, same as the inotify walk.
func (b *pollBackend) AddRoot(ctx context.Context, root string) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errBackendClosed
	}
	rs := b.roots[root]
	if rs == nil {
		rs = &pollRoot{}
		b.roots[root] = rs
	}
	rs.gen++
	gen := rs.gen
	b.mu.Unlock()

	snap, err := b.snapshot(ctx, root, func(dirs int) {
		b.mu.Lock()
		if cur := b.roots[root]; cur != nil && cur.gen == gen {
			cur.dirs = dirs
		}
		b.mu.Unlock()
	})
	if err != nil {
		return err
	}
	for path, entry := range snap.entries {
		entry.reported = true
		snap.entries[path] = entry
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.roots[root]
	if cur == nil || cur.gen != gen || b.closed {
		return errRootReleased
	}
	// A poll that sampled this generation walked a tree that was still being
	// recorded. Bump again so it discards that listing instead of reporting
	// every file already here as a new one.
	cur.gen++
	cur.entries = snap.entries
	cur.dirs = countDirs(snap.entries)
	return nil
}

// RemoveRoot forgets root. A listing already in flight keeps its result to
// itself because the generation no longer matches.
func (b *pollBackend) RemoveRoot(root string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rs := b.roots[root]; rs != nil {
		rs.gen++
		delete(b.roots, root)
	}
}

// pollOnce lists every root once. A listing still running from the last
// interval is left to finish; the next tick runs when it is done.
func (b *pollBackend) pollOnce() {
	b.mu.Lock()
	if b.closed || b.polling {
		b.mu.Unlock()
		return
	}
	b.polling = true
	roots := make([]string, 0, len(b.roots))
	for root := range b.roots {
		roots = append(roots, root)
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.polling = false
		b.mu.Unlock()
	}()

	for _, root := range roots {
		if b.ctx.Err() != nil {
			return
		}
		b.pollRoot(root)
	}
}

func (b *pollBackend) pollRoot(root string) {
	b.mu.Lock()
	rs := b.roots[root]
	if rs == nil {
		b.mu.Unlock()
		return
	}
	gen := rs.gen
	old := rs.entries
	b.mu.Unlock()

	started := time.Now()
	snap, err := b.snapshot(b.ctx, root, nil)
	if err != nil {
		if b.ctx.Err() == nil {
			b.log.Warn("library poll skipped a folder it could not list", "path", root, "err", err)
		}
		return
	}
	if elapsed := time.Since(started); elapsed > b.interval {
		b.log.Warn("library poll took longer than its interval", "path", root, "elapsed", elapsed.Round(time.Second))
	}
	for _, ev := range b.diff(root, gen, old, snap) {
		select {
		case b.events <- ev:
		case <-b.ctx.Done():
			return
		}
	}
}

// diff reports settled changes since old and stores the merged listing when
// gen is still current. A file is reported once two listings agree; a
// deletion is reported only for a path an earlier listing already reported.
func (b *pollBackend) diff(root string, gen uint64, old map[string]pollEntry, snap pollSnap) []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	rs := b.roots[root]
	if rs == nil || rs.gen != gen || b.closed {
		return nil
	}
	next := snap.entries
	var gone []string
	for path, prev := range old {
		if _, ok := next[path]; ok {
			continue
		}
		if underIncomplete(path, snap.incomplete) {
			next[path] = prev
			continue
		}
		if prev.reported && path != root {
			gone = append(gone, path)
		}
	}
	var events []Event
	for _, path := range topmostPaths(gone) {
		events = append(events, eventAt(path, EventDelete, old[path].isDir))
	}
	for path, cur := range next {
		if path == root {
			continue
		}
		prev, seen := old[path]
		if cur.isDir {
			if seen {
				cur.reported = prev.reported
				next[path] = cur
			}
			continue
		}
		if !seen || !sameContent(prev, cur) {
			cur.reported = false
			next[path] = cur
			continue
		}
		if !prev.reported {
			events = append(events, eventAt(path, EventCloseWrite, false))
		}
		cur.reported = true
		next[path] = cur
	}
	rs.entries = next
	rs.dirs = countDirs(next)
	return events
}

func eventAt(path string, kind EventKind, isDir bool) Event {
	return Event{Kind: kind, Dir: filepath.Dir(path), Name: filepath.Base(path), IsDir: isDir}
}

func sameContent(a, b pollEntry) bool {
	if a.isDir || b.isDir {
		return a.isDir && b.isDir
	}
	if a.size != b.size {
		return false
	}
	d := a.mtime.Sub(b.mtime)
	if d < 0 {
		d = -d
	}
	return d < pollStableSkew
}

func countDirs(entries map[string]pollEntry) int {
	n := 0
	for _, entry := range entries {
		if entry.isDir {
			n++
		}
	}
	return n
}

// underIncomplete reports whether path is a directory Silo could not list,
// or anything that was inside one.
func underIncomplete(path string, incomplete map[string]struct{}) bool {
	for dir := range incomplete {
		if path == dir || isBelow(path, dir) {
			return true
		}
	}
	return false
}

// topmostPaths drops any path that sits inside another path in the list, so
// a removed folder is one event rather than one per file that was in it.
func topmostPaths(paths []string) []string {
	sort.Strings(paths)
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		covered := false
		for _, kept := range out {
			if path == kept || isBelow(path, kept) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, path)
		}
	}
	return out
}

type pollWalk struct {
	root       string
	rootPoint  string
	mounts     map[string]bool
	visited    map[string]struct{}
	entries    map[string]pollEntry
	incomplete map[string]struct{}
	dirs       int
	progress   func(int)
}

func (b *pollBackend) snapshot(ctx context.Context, root string, progress func(int)) (pollSnap, error) {
	if err := ctx.Err(); err != nil {
		return pollSnap{}, err
	}
	physical, err := fspath.EvalSymlinks(root)
	if err != nil {
		physical = root
	}
	physical = filepath.Clean(physical)
	mounts := unsupportedMountPoints()
	w := &pollWalk{
		root:       root,
		rootPoint:  mountPointOf(mounts, physical),
		mounts:     mounts,
		visited:    make(map[string]struct{}),
		entries:    make(map[string]pollEntry),
		incomplete: make(map[string]struct{}),
		progress:   progress,
	}
	if err := w.dir(ctx, root, physical); err != nil {
		return pollSnap{}, err
	}
	return pollSnap{entries: w.entries, incomplete: w.incomplete}, nil
}

func (w *pollWalk) dir(ctx context.Context, logical, physical string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	physical = filepath.Clean(physical)
	if _, seen := w.visited[physical]; seen {
		return nil
	}
	w.visited[physical] = struct{}{}
	w.entries[logical] = pollEntry{isDir: true}
	w.dirs++
	if w.progress != nil {
		w.progress(w.dirs)
	}
	listed, err := fspath.ReadDir(logical)
	if err != nil {
		if logical == w.root {
			return err
		}
		w.incomplete[logical] = struct{}{}
		return nil
	}
	if dirSkipped(logical, listed) {
		return nil
	}
	for _, entry := range listed {
		if err := w.child(ctx, logical, physical, entry); err != nil {
			return err
		}
	}
	return nil
}

func (w *pollWalk) child(ctx context.Context, logical, physical string, entry os.DirEntry) error {
	name := entry.Name()
	if ignoreFile(name) || ignoredName(name) || (entry.IsDir() && ignoredDir(name)) {
		return nil
	}
	childLogical := filepath.Join(logical, name)
	childPhysical := filepath.Join(physical, name)
	if entry.Type()&os.ModeSymlink != 0 {
		return w.symlink(ctx, childLogical, physical, name)
	}
	if entry.IsDir() {
		if w.leavesMount(childPhysical) {
			return nil
		}
		return w.dir(ctx, childLogical, childPhysical)
	}
	if !entry.Type().IsRegular() {
		return nil
	}
	info, err := entry.Info()
	if err != nil {
		return nil
	}
	w.entries[childLogical] = pollEntry{size: info.Size(), mtime: info.ModTime()}
	return nil
}

func (w *pollWalk) symlink(ctx context.Context, path, physicalParent, name string) error {
	if linkLeavesPolledMount(w.mounts, path, physicalParent, w.rootPoint) {
		return nil
	}
	resolved, err := fspath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	info, err := fspath.Stat(resolved)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		if ignoredDir(name) {
			return nil
		}
		resolved = filepath.Clean(resolved)
		if w.leavesMount(resolved) {
			return nil
		}
		return w.dir(ctx, path, resolved)
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	w.entries[path] = pollEntry{size: info.Size(), mtime: info.ModTime()}
	return nil
}

// leavesMount reports whether physical sits on a network filesystem mounted
// inside the folder being polled. The folder's own filesystem is not skipped:
// that is the one this walk is listing.
func (w *pollWalk) leavesMount(physical string) bool {
	if w.rootPoint == "" {
		return false
	}
	point := mountPointOf(w.mounts, physical)
	return point != "" && point != w.rootPoint && w.mounts[point]
}

func linkLeavesPolledMount(mounts map[string]bool, path, physicalParent, rootPoint string) bool {
	if rootPoint == "" {
		return false
	}
	target, err := fspath.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(physicalParent, target)
	}
	target = filepath.Clean(target)
	point := mountPointOf(mounts, target)
	return point != "" && point != rootPoint && mounts[point]
}

func mountPointOf(mounts map[string]bool, physical string) string {
	best := ""
	for point := range mounts {
		if (physical == point || isBelow(physical, point)) && len(point) > len(best) {
			best = point
		}
	}
	return best
}
