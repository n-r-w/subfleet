package fswatch

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// errBroadRoot prevents starting recursive streams on broad Host roots.
var errBroadRoot = errors.New("recursive native observation of filesystem root or home is unsupported")

// platform owns the vnode reference set and recursive stream lifetimes.
type platform struct {
	// streamLimit caps steady-state recursive streams.
	streamLimit int
	// nodeLimit caps narrow descriptors, including shared guards.
	nodeLimit int
	// vnode drains the active vnode queue.
	vnode *vnodeSource
	// nodes indexes vnode descriptors by physical path.
	nodes map[string]*darwinNode
	// streams indexes recursive streams by requested physical path.
	streams map[string]*fseStream
	// interests tracks current bindings independently of shared registrations.
	interests map[string]*darwinInterest
	// closeErr retains native close errors until shutdown.
	closeErr error
}

// newPlatform initializes the owner without opening native resources for idle demand.
func newPlatform(config Config) *platform {
	streams, nodes := config.DarwinStreams, config.DarwinDescriptors
	if streams <= 0 {
		streams = defaultDarwinStreams
	}
	if nodes <= 0 {
		nodes = defaultDarwinVnodes
	}
	return &platform{
		streamLimit: streams, nodeLimit: nodes, vnode: nil, nodes: make(map[string]*darwinNode),
		streams: make(map[string]*fseStream), interests: make(map[string]*darwinInterest), closeErr: nil,
	}
}

// apply installs one requested binding and fences older stream generations.
func (p *platform) apply(s *Service, target liveworkspace.WatchTarget) {
	if target.Mode == liveworkspace.WatchModeNarrowFile {
		target.Path = darwinFileWatchPath(target.Path)
		s.targets[target.ID] = target
	}
	state := p.interests[target.ID]
	if state == nil {
		state = &darwinInterest{}
		p.interests[target.ID] = state
	}
	force := state.stream != nil && state.generation != target.Generation
	state.generation = target.Generation
	p.install(s, target, state, force)
}

// install arms guards before the viewed vnode or the recursive stream.
func (p *platform) install(s *Service, target liveworkspace.WatchTarget, state *darwinInterest, force bool) {
	paths := vnodePaths(target)
	p.pruneNodes(target.ID, paths)
	armed, err := p.armVnodes(s, target, paths)
	unresolved := target.Path
	switch {
	case err != nil:
		unresolved = paths[armed]
		// A failed prefix leaves its former suffix unreachable, even if those fds still work.
		p.pruneNodes(target.ID, paths[:armed])
	case target.Mode == liveworkspace.WatchModeRecursive:
		err = p.armStream(s, target, state, force)
	default:
		p.dropStream(target.ID, state)
	}
	if err != nil {
		state.unresolved = unresolved
		state.capacityBlocked = errors.Is(err, errCapacity) || errors.Is(err, unix.EMFILE) ||
			errors.Is(err, unix.ENFILE) || errors.Is(err, unix.ENOSPC)
		// A stream for an obsolete request or an invalid root cannot advertise healthy coverage.
		p.dropStream(target.ID, state)
		s.note(target, liveworkspace.WatchUnavailable, unresolved, err)
		return
	}
	state.unresolved = ""
	state.capacityBlocked = false
	s.note(target, liveworkspace.WatchReady, "", nil)
}

// release drops one interest without closing resources still claimed by its peers.
func (p *platform) release(id string) {
	p.pruneNodes(id, nil)
	if state := p.interests[id]; state != nil {
		p.dropStream(id, state)
		delete(p.interests, id)
	}
}

// close detaches all callbacks and releases native descriptors.
func (p *platform) close() error {
	for _, stream := range p.streams {
		stream.stop(true)
	}
	for path, node := range p.nodes {
		p.closeNode(path, node)
	}
	if p.vnode != nil {
		p.closeErr = errors.Join(p.closeErr, p.vnode.close())
	}
	return p.closeErr
}

// drain consumes vnode and recursive input without mixing their registration scopes.
func (p *platform) drain(s *Service) {
	if p.vnode != nil {
		p.drainVnodes(s)
	}
	// Recovery may replace the current stream; detached queues are never delivered.
	for path, stream := range p.streams {
		paths, loss := stream.inbox.take()
		if loss != nil {
			p.streamLoss(s, stream, loss)
			continue
		}
		for id := range stream.users {
			target := s.targets[id]
			for native := range paths {
				if mapped, ok := stream.mapPath(path, native); ok && targetHint(target, mapped) {
					s.change(target, mapped)
				}
			}
		}
	}
}

// streamLoss replaces the affected stream only, retaining the native cause for each subscriber.
func (p *platform) streamLoss(s *Service, stream *fseStream, cause error) {
	users := slices.Collect(maps.Keys(stream.users))
	for _, id := range users {
		target, state := s.targets[id], p.interests[id]
		s.note(target, liveworkspace.WatchLoss, "", cause)
		p.install(s, target, state, state.stream == stream)
	}
}

// armStream reuses or replaces a stream, starting its replacement before retiring the predecessor.
func (p *platform) armStream(s *Service, target liveworkspace.WatchTarget, state *darwinInterest, force bool) error {
	id, err := entry(target.Path, true)
	if err != nil {
		return err
	}
	if broadDarwinRoot(target.Path, id) {
		return errBroadRoot
	}
	current := p.streams[target.Path]
	if current != nil && !force && current.identity == id {
		if state.stream != current {
			p.dropStream(target.ID, state)
			state.stream = current
			current.users[target.ID] = target.SkipDir
			current.publishPruning()
		}
		return nil
	}
	// Only a cutover that releases its predecessor may transiently overlap the stream budget.
	if current == nil && len(p.streams) >= p.streamLimit && (state.stream == nil || len(state.stream.users) != 1) {
		return errCapacity
	}
	users := make(streamUsers)
	if current != nil {
		maps.Copy(users, current.users)
	}
	users[target.ID] = target.SkipDir
	next, err := startFSE(s.wake, target.Path, id, users)
	if err != nil {
		return err
	}
	if checkErr := validateStream(target.Path, id); checkErr != nil {
		next.stop(true)
		return checkErr
	}
	p.cutoverStream(s, target, state, current, next)
	return nil
}

// validateStream verifies that the name still binds to the same entry after starting the stream.
func validateStream(path string, id liveworkspace.PhysicalID) error {
	if after, err := entry(path, true); err != nil || after != id {
		return errors.Join(errBinding, err)
	}
	return nil
}

// cutoverStream moves current references to the started source and detaches the old one.
func (p *platform) cutoverStream(s *Service, target liveworkspace.WatchTarget,
	state *darwinInterest, current, next *fseStream,
) {
	if state.stream != current {
		p.dropStream(target.ID, state)
	}
	p.streams[target.Path] = next
	state.stream = next
	if current == nil {
		return
	}
	current.stop(true)
	// The old stream cannot reliably replay its paths at the new generation. Preserve loss and
	// schedule an authoritative read for every migrated consumer, including unchanged peers.
	_, loss := current.inbox.take()
	for user := range current.users {
		p.interests[user].stream = next
		peer := s.targets[user]
		if loss != nil {
			s.note(peer, liveworkspace.WatchLoss, "", loss)
		}
		if user != target.ID {
			s.note(peer, liveworkspace.WatchReady, "", nil)
		}
	}
}

// dropStream retires a recursive source once no remaining interest references it.
func (p *platform) dropStream(id string, state *darwinInterest) {
	stream := state.stream
	if stream == nil {
		return
	}
	state.stream = nil
	delete(stream.users, id)
	if len(stream.users) != 0 {
		stream.publishPruning()
	} else {
		for path, active := range p.streams {
			if active == stream {
				delete(p.streams, path)
				break
			}
		}
		stream.stop(true)
	}
}

// drainVnodes validates name guards instead of routing unrelated sibling activity.
func (p *platform) drainVnodes(s *Service) {
	events, loss := p.vnode.inbox.take()
	if loss != nil {
		p.rebuildVnodes(s, loss)
		return
	}
	if len(events) == 0 {
		return
	}
	repair := make(map[string]struct{})
	for path, node := range p.nodes {
		// Reused descriptors can produce an extra hint but cannot certify a binding:
		// each affected target validates the current pathname before re-arming.
		flags, ok := events[uint64(node.fd)] //nolint:gosec // Only live nonnegative descriptors are stored.
		if !ok {
			continue
		}
		for id := range node.users {
			target, state := s.targets[id], p.interests[id]
			if flags&unix.NOTE_REVOKE != 0 || p.bindingChanged(target, state) || state.retryFrom(path) {
				repair[id] = struct{}{}
			} else if state.unresolved == "" && target.Path == path && target.Mode != liveworkspace.WatchModeRecursive {
				s.change(target, path)
			}
		}
		if flags&unix.NOTE_REVOKE != 0 {
			p.closeNode(path, node)
		}
	}
	for id := range repair {
		target, state := s.targets[id], p.interests[id]
		s.note(target, liveworkspace.WatchLoss, "", errBinding)
		p.install(s, target, state, false)
		s.change(target, target.Path)
	}
}

// rebuildVnodes replaces only the lost vnode source, not healthy independent FSEvents streams.
func (p *platform) rebuildVnodes(s *Service, reason error) {
	for path, node := range p.nodes {
		p.closeNode(path, node)
	}
	reason = errors.Join(reason, p.vnode.close())
	p.vnode = nil
	for id, target := range s.targets {
		s.note(target, liveworkspace.WatchLoss, "", reason)
		p.install(s, target, p.interests[id], false)
	}
}

// bindingChanged checks only paths bound to the target, not names of siblings or descendants.
func (p *platform) bindingChanged(target liveworkspace.WatchTarget, state *darwinInterest) bool {
	for _, path := range vnodePaths(target) {
		if path == state.unresolved {
			break
		}
		file := isNarrowLeaf(target, path)
		id, err := entry(path, !file)
		node := p.nodes[path]
		// An absent leaf has no vnode to compare; the already validated guards cover it.
		if file && node == nil && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || node == nil || node.identity != id {
			return true
		}
	}
	if state.stream != nil {
		id, err := entry(target.Path, true)
		return err != nil || id != state.stream.identity
	}
	return false
}

// armVnodes installs only the selected entry and its directory guards.
func (p *platform) armVnodes(s *Service, target liveworkspace.WatchTarget, paths []string) (int, error) {
	if p.vnode == nil && len(paths) != 0 {
		source, err := openVnodeSource(s.wake)
		if err != nil {
			return 0, err
		}
		p.vnode = source
	}
	for i, path := range paths {
		if err := p.attachNode(target, path); err != nil {
			return i, err
		}
	}
	return len(paths), nil
}

// attachNode shares one descriptor for a path and re-arms it if the inode is replaced.
func (p *platform) attachNode(target liveworkspace.WatchTarget, path string) error {
	file := isNarrowLeaf(target, path)
	actual, err := entry(path, !file)
	old := p.nodes[path]
	users := make(map[string]struct{})
	if old != nil {
		if old.identity == actual {
			// A type mismatch belongs only to the requesting interest, not the existing binding.
			if err == nil {
				old.users[target.ID] = struct{}{}
			}
			return err
		}
		users = old.users
		p.closeNode(path, old)
	}
	// Guards are armed root-first. The parent vnode can detect creation of a missing leaf.
	if file && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(p.nodes) >= p.nodeLimit {
		return errCapacity
	}
	node, err := p.vnode.watch(path, !file, actual)
	if err != nil {
		return err
	}
	node.users = users
	node.users[target.ID] = struct{}{}
	p.nodes[path] = node
	return nil
}

// pruneNodes preserves reference sharing while dropping guards outside the new scope.
func (p *platform) pruneNodes(id string, keep []string) {
	for path, node := range p.nodes {
		if slices.Contains(keep, path) {
			continue
		}
		delete(node.users, id)
		if len(node.users) == 0 {
			p.closeNode(path, node)
		}
	}
}

// closeNode removes the stale binding before its descriptor can be reused.
func (p *platform) closeNode(path string, node *darwinNode) {
	delete(p.nodes, path)
	if err := unix.Close(node.fd); err != nil {
		p.closeErr = errors.Join(p.closeErr, fmt.Errorf("close vnode for %s: %w", path, err))
	}
}

// darwinInterest links one logical request to its shared native resources.
type darwinInterest struct {
	// stream is the recursive source, absent for narrow or failed demand.
	stream *fseStream
	// generation fences stream replacement on demand changes.
	generation uint64
	// unresolved is the first component that could not be armed; its suffix is not bound.
	unresolved string
	// capacityBlocked leaves unchanged admission failures to capacity release and explicit retry.
	capacityBlocked bool
}

// retryFrom limits ordinary failed-name wakeups to the parent of the failed component.
func (i *darwinInterest) retryFrom(path string) bool {
	return i.unresolved != "" && !i.capacityBlocked && filepath.Dir(i.unresolved) == path
}

// isNarrowLeaf distinguishes the viewed file from its required directory guards.
func isNarrowLeaf(target liveworkspace.WatchTarget, path string) bool {
	return target.Mode == liveworkspace.WatchModeNarrowFile && path == target.Path
}

// darwinFileWatchPath accepts the standard macOS aliases used by temporary files and transcript paths.
func darwinFileWatchPath(path string) string {
	const privateRoot = "/private"
	for _, alias := range [...]string{"/tmp", "/var"} {
		if rel, ok := relativeChild(alias, path); ok {
			physical := privateRoot + alias
			// Resolve only the OS alias; all remaining components must pass the no-follow guards.
			if resolved, err := filepath.EvalSymlinks(alias); err == nil && resolved == physical {
				return filepath.Join(physical, rel)
			}
			break
		}
	}
	return path
}

// vnodePaths enumerates only guards and the narrow target; FSEvents owns the recursive root itself.
func vnodePaths(target liveworkspace.WatchTarget) []string {
	path := target.Path
	if target.Mode == liveworkspace.WatchModeRecursive {
		path = filepath.Dir(path)
	}
	return ancestors(path)
}

// broadDarwinRoot checks root and home by identity so an alias cannot enable recursive Host watching.
func broadDarwinRoot(path string, identity liveworkspace.PhysicalID) bool {
	if path == filepath.Dir(path) {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if path == home {
		return true
	}
	homeID, err := entry(home, true)
	return err == nil && homeID == identity
}

// deviceID preserves the native Darwin device identifier's 32-bit pattern.
func deviceID(dev int32) uint64 {
	return uint64(uint32(dev)) //nolint:gosec // Intentional bit-pattern conversion of Darwin dev_t.
}
