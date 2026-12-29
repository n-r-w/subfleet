package fswatch

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// Linux topology edges that may change a registered directory binding.
const topologyOps = fsnotify.Create | fsnotify.Remove | fsnotify.Rename | fsnotify.Chmod

// platform owns one shared inotify namespace and all directory bindings.
type platform struct {
	// limit caps the number of registered paths.
	limit int
	// source holds the current kernel reader and its bounded queue.
	source *linuxSource
	// dirs indexes current registrations by pathname.
	dirs map[string]*linuxDir
	// identities prevents ambiguous names for a single inotify watch descriptor.
	identities map[liveworkspace.PhysicalID]string
	// interests tracks unresolved portions by interest, independently of shared registrations.
	interests map[string]*linuxInterest
	// uncertain carries a binding or kernel removal error requiring source recreation.
	uncertain error
}

// newPlatform initializes the owner without allocating kernel resources for idle demand.
func newPlatform(config Config) *platform {
	limit := config.LinuxDirectories
	if limit <= 0 {
		limit = defaultLinuxDirs
	}
	return &platform{
		limit: limit, source: nil, dirs: make(map[string]*linuxDir),
		identities: make(map[liveworkspace.PhysicalID]string), interests: make(map[string]*linuxInterest),
		uncertain: nil,
	}
}

// apply installs or reconciles one interest in the current namespace.
func (p *platform) apply(s *Service, target liveworkspace.WatchTarget) {
	if p.source == nil {
		source, err := openLinuxSource(s.wake)
		if err != nil {
			s.note(target, liveworkspace.WatchUnavailable, target.Path, err)
			return
		}
		p.source = source
	}
	if !p.checkBindings() {
		p.rebuild(s, errBinding)
		return
	}
	interest := p.interests[target.ID]
	if interest != nil && interest.path == target.Path && interest.mode == target.Mode &&
		interest.generation == target.Generation && len(interest.failures) != 0 {
		p.retry(s, target, interest)
	} else {
		p.install(s, target)
	}
	if p.uncertain != nil {
		p.rebuild(s, p.uncertain)
	}
}

// install arms guards from the filesystem root inward before walking the target.
func (p *platform) install(s *Service, target liveworkspace.WatchTarget) {
	p.prune(target)
	interest := newLinuxInterest(target)
	p.interests[target.ID] = interest
	root := directoryRoot(target)
	for _, path := range ancestors(root) {
		if err := p.addDir(target.ID, path); err != nil {
			interest.fail(path, err)
			p.report(s, target, interest)
			return
		}
	}
	switch target.Mode {
	case liveworkspace.WatchModeRecursive:
		p.walk(s, target, interest, root)
	case liveworkspace.WatchModeNarrowFile:
		interest.checkFile(target.Path)
	case liveworkspace.WatchModeNarrowDir:
		// The guard chain already ends at the directory.
	}
	p.report(s, target, interest)
}

// retry revisits failed portions, retaining working registrations.
func (p *platform) retry(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest) {
	for path, reason := range maps.Clone(interest.failures) {
		if errors.Is(reason, errCapacity) && len(p.dirs) >= p.limit {
			continue
		}
		if under(path, directoryRoot(target)) {
			p.install(s, target)
			return
		}
		if target.Mode == liveworkspace.WatchModeNarrowFile {
			interest.checkFile(target.Path)
		} else if _, full := p.repairBranch(s, target, interest, path); full {
			p.install(s, target)
			return
		}
	}
	p.report(s, target, interest)
}

// prune drops only this interest's registrations outside its current scope.
func (p *platform) prune(target liveworkspace.WatchTarget) {
	root := directoryRoot(target)
	for path, dir := range p.dirs {
		if _, claimed := dir.users[target.ID]; !claimed {
			continue
		}
		if under(path, root) || (target.Mode == liveworkspace.WatchModeRecursive &&
			under(root, path) && !skipTree(target, path, true)) {
			continue
		}
		p.dropClaim(target.ID, path, dir)
	}
}

// release drops one interest's claims without affecting nested interests.
func (p *platform) release(id string) {
	for path, dir := range p.dirs {
		p.dropClaim(id, path, dir)
	}
	delete(p.interests, id)
}

// close stops the inotify reader.
func (p *platform) close() error {
	if p.source == nil {
		return nil
	}
	return p.source.close()
}

// drain reconciles topology edges before publishing changes observed by the reader.
func (p *platform) drain(s *Service) {
	if p.source == nil {
		return
	}
	paths, loss := p.source.inbox.take()
	if loss != nil {
		p.rebuild(s, loss)
		return
	}
	if p.uncertain != nil {
		p.rebuild(s, p.uncertain)
		return
	}
	p.retireMoved(s, paths)
	for id, target := range s.targets {
		if interest := p.interests[id]; interest != nil {
			p.reconcile(s, target, interest, paths)
		}
	}
	if p.uncertain != nil {
		p.rebuild(s, p.uncertain)
	}
}

// reconcile handles only guard changes or affected recursive branches, never walks on ordinary writes.
func (p *platform) reconcile(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest,
	paths map[string]fsnotify.Op,
) {
	root := directoryRoot(target)
	full, repaired := false, false
	for path, flags := range paths {
		if !targetHint(target, path) {
			continue
		}
		s.change(target, path)
		if flags&topologyOps == 0 {
			continue
		}
		switch {
		case under(path, root):
			if p.dirs[path] == nil || len(interest.failures) != 0 || flags&fsnotify.Chmod != 0 {
				full = true
			}
		case target.Mode == liveworkspace.WatchModeRecursive:
			branch, guard := p.repairBranch(s, target, interest, path)
			repaired, full = repaired || branch, full || guard
		case target.Mode == liveworkspace.WatchModeNarrowFile:
			// The guard case above already handled ancestors; the only remaining match is the file itself.
			if interest.checkFile(path) {
				repaired = true
			}
		}
	}
	if full {
		p.install(s, target)
	} else if repaired {
		p.report(s, target, interest)
	}
}

// retireMoved frees obsolete names before any new names compete for the same watch budget.
func (p *platform) retireMoved(s *Service, paths map[string]fsnotify.Op) {
	for path, flags := range paths {
		if flags&topologyOps == 0 || p.dirs[path] == nil {
			continue
		}
		id, err := entry(path, true)
		// Removal and rename invalidate even an equal identity: the inode number
		// can be recycled immediately, and fsnotify may have discarded the old watch.
		if err == nil && id == p.dirs[path].identity && flags&(fsnotify.Remove|fsnotify.Rename) == 0 {
			continue
		}
		p.retireBranch(s, path, errors.Join(errBinding, err))
	}
}

// retireBranch invalidates the prefix and all claims bound through it.
func (p *platform) retireBranch(s *Service, path string, reason error) {
	for name, dir := range p.dirs {
		if !under(path, name) {
			continue
		}
		for id := range dir.users {
			s.note(s.targets[id], liveworkspace.WatchLoss, "", reason)
			p.interests[id].fail(path, reason)
		}
		p.removeDir(name, dir)
	}
}

// repairBranch updates one branch or requests guard repair when its bound prefix is gone.
func (p *platform) repairBranch(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest,
	path string,
) (changed, guard bool) {
	if skipTree(target, path, false) {
		return false, false
	}
	if ancestor, stale := p.unboundParent(target.ID, path); ancestor != "" {
		// A queued hint names the old tree. Repair from the first unbound component,
		// never through it. An independent nested interest still validates its own chain.
		if stale != nil {
			p.retireBranch(s, ancestor, stale)
		}
		if under(ancestor, target.Path) {
			return false, true
		}
		path = ancestor
	}
	return p.repairDirectory(s, target, interest, path), false
}

// unboundParent identifies the first unclaimed or unbound parent, with a cause only for a stale registration.
func (p *platform) unboundParent(id, path string) (string, error) {
	for _, parent := range ancestors(filepath.Dir(path)) {
		dir := p.dirs[parent]
		if dir == nil {
			return parent, nil
		}
		actual, err := entry(parent, true)
		if err != nil || actual != dir.identity {
			return parent, errors.Join(errBinding, err)
		}
		if _, claimed := dir.users[id]; !claimed {
			return parent, nil
		}
	}
	return "", nil
}

// repairDirectory walks a child only after its parents are validated.
func (p *platform) repairDirectory(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest,
	path string,
) bool {
	_, wasMissing := interest.failures[path]
	interest.clear(path)
	info, err := os.Lstat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			interest.fail(path, err)
			return true
		}
		return wasMissing
	}
	if !info.IsDir() {
		return wasMissing
	}
	p.walk(s, target, interest, path)
	return true
}

// rebuild creates a fresh kernel namespace when queued paths or descriptor mapping cannot be trusted.
func (p *platform) rebuild(s *Service, reason error) {
	reason = errors.Join(reason, p.close())
	p.source = nil
	p.uncertain = nil
	clear(p.dirs)
	clear(p.identities)
	clear(p.interests)
	source, err := openLinuxSource(s.wake)
	p.source = source
	for _, id := range slices.Sorted(maps.Keys(s.targets)) {
		target := s.targets[id]
		s.note(target, liveworkspace.WatchLoss, "", reason)
		if err != nil {
			s.note(target, liveworkspace.WatchUnavailable, target.Path, err)
			continue
		}
		p.install(s, target)
	}
}

// checkBindings sees unexpected registration removal during explicit reconciliation.
func (p *platform) checkBindings() bool {
	// fsnotify v1.9.0 drops IN_UNMOUNT and IN_IGNORED. Detect missing mappings on
	// reconciliation, or changed identities on other observable edges; never poll.
	paths := p.source.watcher.WatchList()
	if len(paths) != len(p.dirs) {
		return false
	}
	for _, path := range paths {
		if p.dirs[path] == nil {
			return false
		}
	}
	return true
}

// addDir reuses a physical registration or installs and validates a new binding.
func (p *platform) addDir(user, path string) error {
	identity, err := entry(path, true)
	if err != nil {
		return err
	}
	if dir := p.dirs[path]; dir != nil {
		if dir.identity == identity {
			dir.users[user] = struct{}{}
			return nil
		}
		p.uncertain = fmt.Errorf("%w: %s", errBinding, path)
		return p.uncertain
	}
	if alias, ok := p.identities[identity]; ok {
		return fmt.Errorf("%w: %s already watched as %s", errBinding, path, alias)
	}
	if len(p.dirs) >= p.limit {
		return errCapacity
	}
	if addErr := p.source.watcher.Add(path); addErr != nil {
		return addErr
	}
	p.dirs[path] = &linuxDir{
		identity: identity,
		users:    map[string]struct{}{user: {}},
	}
	p.identities[identity] = path
	if actual, checkErr := entry(path, true); checkErr != nil || actual != identity {
		p.uncertain = errors.Join(errBinding, checkErr)
		return p.uncertain
	}
	return nil
}

// dropClaim releases the directory only after its last interest goes away.
func (p *platform) dropClaim(id, path string, dir *linuxDir) {
	delete(dir.users, id)
	if len(dir.users) == 0 {
		p.removeDir(path, dir)
	}
}

// removeDir retires the known namespace entry before it can be reused.
func (p *platform) removeDir(path string, dir *linuxDir) {
	delete(p.dirs, path)
	delete(p.identities, dir.identity)
	if err := p.source.watcher.Remove(path); err != nil && !errors.Is(err, fsnotify.ErrNonExistentWatch) &&
		!errors.Is(err, unix.EINVAL) {
		p.uncertain = err
	}
}

// report preserves the original unresolved-path error instead of treating partial coverage as healthy.
func (p *platform) report(s *Service, target liveworkspace.WatchTarget, interest *linuxInterest) {
	if path, err := interest.unavailable(); err != nil {
		s.note(target, liveworkspace.WatchUnavailable, path, err)
	} else {
		s.note(target, liveworkspace.WatchReady, "", nil)
	}
}

// linuxDir is a registered directory with reference ownership by logical interest.
type linuxDir struct {
	// identity fences replacements at the same path.
	identity liveworkspace.PhysicalID
	// users is the reference set (its size is the reference count).
	users map[string]struct{}
}

// linuxSource isolates event reads from topology and filesystem traversal.
type linuxSource struct {
	watcher *fsnotify.Watcher
	inbox   *inbox[string, fsnotify.Op]
	// done closes when both fsnotify channels finish draining.
	done chan struct{}
}

// openLinuxSource starts the drain before the first Add call.
func openLinuxSource(wake chan<- struct{}) (*linuxSource, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	source := &linuxSource{
		watcher: watcher,
		inbox:   newInbox[string, fsnotify.Op](wake),
		done:    make(chan struct{}),
	}
	go source.read()
	return source, nil
}

// read consumes both native channels even while the topology owner is blocked on disk.
func (s *linuxSource) read() {
	defer close(s.done)
	events, errs := s.watcher.Events, s.watcher.Errors
	for events != nil || errs != nil {
		select {
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			s.enqueue(event)
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			s.inbox.push("", 0, err)
		}
	}
}

// enqueue transfers a native path edge to the reader inbox.
func (s *linuxSource) enqueue(event fsnotify.Event) {
	// fsnotify concatenates the root watch name and "/", producing a double slash.
	s.inbox.push(filepath.Clean(event.Name), event.Op, nil)
}

// close stops and joins the source before its mapping is discarded.
func (s *linuxSource) close() error {
	err := s.watcher.Close()
	<-s.done
	return err
}

// deviceID preserves the native Linux device identifier.
func deviceID(dev uint64) uint64 { return dev }
