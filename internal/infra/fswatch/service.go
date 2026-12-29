// Package fswatch adapts native filesystem notifications to the live workspace port.
package fswatch

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// Limits for pending physical paths and native registrations.
const (
	pathLimit            = 4096
	defaultLinuxDirs     = 16384
	defaultDarwinStreams = 128
	defaultDarwinVnodes  = 512
	gitDirectory         = ".git"
)

// Coverage errors shared by the native backends.
var (
	errCapacity = errors.New("native watch capacity exhausted")
	errPressure = errors.New("native watch pending path limit exceeded")
	errBinding  = errors.New("native watch path binding changed")
)

// Config overrides platform capacity limits; zero selects the default.
type Config struct {
	// LinuxDirectories limits inotify directory registrations.
	LinuxDirectories int
	// DarwinStreams limits steady-state recursive streams; a serialized replacement can overlap its predecessor.
	DarwinStreams int
	// DarwinDescriptors limits narrow vnode registrations.
	DarwinDescriptors int
}

// Service serializes topology while native producers and the consumer remain independent.
type Service struct {
	// mu protects submissions, which coalesce by interest while the owner is busy.
	mu sync.Mutex
	// commands stores the latest submission per interest.
	commands map[string]command
	// closed fences new submissions and closes stop once.
	closed bool
	// wake coalesces submissions and native readiness.
	wake chan struct{}
	// stop requests shutdown without waiting for a consumer.
	stop chan struct{}
	// done closes after owner and native readers stop.
	done chan struct{}
	// signals delivers consumer notifications.
	signals chan liveworkspace.WatchSignal
	// closeErr is published by closing done.
	closeErr error

	platform *platform
	// targets holds current desired interests, owned by run.
	targets map[string]liveworkspace.WatchTarget
	// outgoing holds undelivered hints, owned by run.
	outgoing map[string]*delivery
}

var _ liveworkspace.NativeWatcher = (*Service)(nil)

// New starts the registration owner. Native initialization failures are reported per target.
func New(config Config) *Service {
	s := &Service{
		mu:       sync.Mutex{},
		commands: make(map[string]command),
		closed:   false,
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		signals:  make(chan liveworkspace.WatchSignal),
		closeErr: nil,
		platform: nil,
		targets:  make(map[string]liveworkspace.WatchTarget),
		outgoing: make(map[string]*delivery),
	}
	s.platform = newPlatform(config)
	go s.run()
	return s
}

// Apply submits an interest without waiting on filesystem I/O.
func (s *Service) Apply(target liveworkspace.WatchTarget) error {
	if target.ID == "" || !filepath.IsAbs(target.Path) || strings.ContainsRune(target.Path, 0) ||
		target.Mode < liveworkspace.WatchModeRecursive || target.Mode > liveworkspace.WatchModeNarrowFile {
		return fs.ErrInvalid
	}
	target.Path = filepath.Clean(target.Path)
	return s.submit(target.ID, command{
		target:  target,
		release: false,
	})
}

// Release retires an interest asynchronously.
func (s *Service) Release(id string) {
	// Release is idempotent, including once shutdown has begun.
	_ = s.submit(id, command{
		target:  liveworkspace.WatchTarget{},
		release: true,
	})
}

// Signals returns the stream of watch signals.
func (s *Service) Signals() <-chan liveworkspace.WatchSignal { return s.signals }

// PhysicalID returns the current entry identity.
func (s *Service) PhysicalID(path string) (liveworkspace.PhysicalID, error) {
	return physicalID(path)
}

// Close stops the registration owner and joins native readers.
func (s *Service) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.stop)
	}
	s.mu.Unlock()
	<-s.done
	return s.closeErr
}

// submit stages a command without delaying the native producer.
func (s *Service) submit(id string, next command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fs.ErrClosed
	}
	if current, ok := s.commands[id]; !ok || next.release || current.release ||
		next.target.Generation >= current.target.Generation {
		s.commands[id] = next
	}
	poke(s.wake)
	return nil
}

// run owns the platform and never waits on the consumer while handling topology.
func (s *Service) run() {
	defer close(s.done)
	defer close(s.signals)
	defer func() { s.closeErr = s.platform.close() }()
	for {
		select {
		case <-s.stop:
			return
		case <-s.wake:
			s.process()
		default:
		}

		out, signal := s.nextSignal()
		select {
		case <-s.stop:
			return
		case <-s.wake:
			s.process()
		case out <- signal:
			s.outgoing[signal.ID].sent(signal.Kind)
		}
	}
}

// process handles releases before acquisitions, then consumes native input.
func (s *Service) process() {
	s.mu.Lock()
	commands := s.commands
	s.commands = make(map[string]command)
	s.mu.Unlock()
	for id, cmd := range commands {
		if cmd.release {
			s.platform.release(id)
			delete(s.targets, id)
			delete(s.outgoing, id)
		}
	}
	for id, cmd := range commands {
		select {
		case <-s.stop:
			return
		default:
		}
		if cmd.release {
			continue
		}
		old, active := s.targets[id]
		if active && cmd.target.Generation < old.Generation {
			continue
		}
		target := cmd.target
		if active && old.Generation == target.Generation {
			// An equal generation is an explicit reconciliation, not a new binding.
			target = old
		} else {
			delete(s.outgoing, id)
		}
		s.targets[id] = target
		s.platform.apply(s, target)
	}
	s.platform.drain(s)
}

// note records one outcome for the current generation.
func (s *Service) note(target liveworkspace.WatchTarget, kind liveworkspace.WatchSignalKind,
	unresolved string, err error,
) {
	s.pending(target.ID).put(liveworkspace.WatchSignal{
		ID:         target.ID,
		Generation: target.Generation,
		Kind:       kind,
		Paths:      nil,
		Unresolved: unresolved,
		Err:        err,
	})
}

// change accumulates paths without allowing a slow consumer to grow the queue.
func (s *Service) change(target liveworkspace.WatchTarget, path string) {
	q := s.pending(target.ID)
	if !q.add(path) {
		s.note(target, liveworkspace.WatchLoss, "", errPressure)
	}
}

// pending returns the delivery state for an active interest.
func (s *Service) pending(id string) *delivery {
	q := s.outgoing[id]
	if q == nil {
		q = &delivery{}
		s.outgoing[id] = q
	}
	return q
}

// nextSignal offers one signal without removing it until the consumer accepts it.
func (s *Service) nextSignal() (chan liveworkspace.WatchSignal, liveworkspace.WatchSignal) {
	for id, q := range s.outgoing {
		if signal, ok := q.next(s.targets[id]); ok {
			return s.signals, signal
		}
		delete(s.outgoing, id)
	}
	return nil, liveworkspace.WatchSignal{}
}

// command is a coalescible replacement or release.
type command struct {
	// target is the desired replacement.
	target liveworkspace.WatchTarget
	// release retires the interest regardless of its generation.
	release bool
}

// poke wakes an owner without waiting for it.
func poke(wake chan<- struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

// under reports whether path is equal to or below root.
func under(root, path string) bool {
	if root == path {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// ancestors lists guard entries in registration order, from the stable filesystem root to the target.
func ancestors(path string) []string {
	var paths []string
	for {
		paths = append(paths, path)
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
	}
	slices.Reverse(paths)
	return paths
}

// skipTree applies the built-in .git exclusion and the consumer's subtree policy.
func skipTree(target liveworkspace.WatchTarget, path string, isDir bool) bool {
	rel, ok := relativeChild(target.Path, path)
	return ok && skipRelativeTree(rel, target.SkipDir, isDir)
}

// relativeChild strips the root only for a strict descendant, without changing filesystem spelling.
func relativeChild(root, path string) (string, bool) {
	rel, ok := strings.CutPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
	return rel, ok && rel != "" && rel[0] != filepath.Separator
}

// skipRelativeTree applies directory policy only where the path is known to represent a directory.
func skipRelativeTree(rel string, skip func(string) bool, isDir bool) bool {
	for rel != "." {
		if filepath.Base(rel) == gitDirectory || (isDir && skip != nil && skip(rel)) {
			return true
		}
		rel = filepath.Dir(rel)
		isDir = true
	}
	return false
}
