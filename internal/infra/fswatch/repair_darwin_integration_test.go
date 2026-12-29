//go:build integration && darwin

package fswatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestDarwinSharedStreamCutover verifies both generations reconcile after pending events on a retired stream.
func TestDarwinSharedStreamCutover(t *testing.T) {
	t.Parallel()
	// Arrange two consumers of one physical stream; hold the owner before draining a real edit.
	root := physicalTemp(t)
	s := darwinOwner(t, Config{
		LinuxDirectories:  0,
		DarwinStreams:     1,
		DarwinDescriptors: 0,
	})
	first, peer := watchTarget(
		root,
		liveworkspace.WatchModeRecursive,
	), watchTarget(
		root,
		liveworkspace.WatchModeRecursive,
	)
	peer.ID, peer.Generation = "peer", 3
	applyDarwin(s, first)
	applyDarwin(s, peer)
	assertDarwinSignal(t, s, first, liveworkspace.WatchReady)
	assertDarwinSignal(t, s, peer, liveworkspace.WatchReady)
	stream := s.platform.streams[root]
	before := filepath.Join(root, "before-cutover")
	require.NoError(t, os.WriteFile(before, nil, 0o600))
	awaitDarwinIngress(t, s, stream, before)

	// Act: change one generation before draining the old stream.
	first.Generation++
	applyDarwin(s, first)

	// Assert the unchanged peer gets a read barrier and both IDs see a later edit.
	assertDarwinSignal(t, s, first, liveworkspace.WatchReady)
	assertDarwinSignal(t, s, peer, liveworkspace.WatchReady)
	after := filepath.Join(root, "after-cutover")
	require.NoError(t, os.WriteFile(after, nil, 0o600))
	awaitDarwinIngress(t, s, s.platform.streams[root], after)
	s.platform.drain(s)
	for _, target := range []liveworkspace.WatchTarget{first, peer} {
		signal := assertDarwinSignal(t, s, target, liveworkspace.WatchChanged)
		require.Contains(t, signal.Paths, after)
		require.NotContains(t, signal.Paths, before)
	}

	// Act and assert: a queued native loss on the next predecessor is retained for both generations.
	old := s.platform.streams[root]
	flag := uint32(eventKernelDropped)
	old.api.receive(0, old.key, 1, nil, unsafe.Pointer(&flag), nil)
	first.Generation++
	applyDarwin(s, first)
	for _, target := range []liveworkspace.WatchTarget{first, peer} {
		require.Error(t, assertDarwinSignal(t, s, target, liveworkspace.WatchLoss).Err)
		assertDarwinSignal(t, s, target, liveworkspace.WatchReady)
	}
}

// TestDarwinIncompatibleVnodeClaim verifies a failed file request cannot retire a peer's directory watch.
func TestDarwinIncompatibleVnodeClaim(t *testing.T) {
	t.Parallel()
	// Arrange a ready directory observer at the path another interest will request as a file.
	root := physicalTemp(t)
	s := darwinOwner(t, Config{})
	directory := watchTarget(root, liveworkspace.WatchModeNarrowDir)
	file := watchTarget(root, liveworkspace.WatchModeNarrowFile)
	file.ID = "file"
	applyDarwin(s, directory)
	assertDarwinSignal(t, s, directory, liveworkspace.WatchReady)
	before := s.platform.nodes[root]

	// Act and assert: only the incompatible claim fails, without replacing the live peer descriptor.
	applyDarwin(s, file)
	require.ErrorIs(t, assertDarwinSignal(t, s, file, liveworkspace.WatchUnavailable).Err, os.ErrInvalid)
	require.Same(t, before, s.platform.nodes[root])

	// Act and assert: a later membership edge still reaches the directory observer.
	require.NoError(t, os.Mkdir(filepath.Join(root, "new-member"), 0o700))
	dispatchDarwinGuard(t, s, root)
	require.Equal(t, []string{root}, assertDarwinSignal(t, s, directory, liveworkspace.WatchChanged).Paths)
}

// TestDarwinFailedGuardWake verifies unrelated ancestors do not retry failed targets.
func TestDarwinFailedGuardWake(t *testing.T) {
	t.Parallel()
	// Arrange a missing file below an existing parent and a second observer at its descriptor limit.
	root := physicalTemp(t)
	parent := filepath.Join(root, "parent")
	require.NoError(t, os.Mkdir(parent, 0o700))
	file, existing := filepath.Join(parent, "file"), filepath.Join(parent, "existing")
	require.NoError(t, os.WriteFile(existing, nil, 0o600))
	target := watchTarget(file, liveworkspace.WatchModeNarrowFile)
	s := darwinOwner(t, Config{})
	applyDarwin(s, target)
	assertDarwinSignal(t, s, target, liveworkspace.WatchReady)
	capped := darwinOwner(t, Config{
		LinuxDirectories:  0,
		DarwinStreams:     0,
		DarwinDescriptors: len(ancestors(parent)),
	})
	cappedTarget := watchTarget(existing, liveworkspace.WatchModeNarrowFile)
	applyDarwin(capped, cappedTarget)
	require.ErrorIs(t, assertDarwinSignal(t, capped, cappedTarget, liveworkspace.WatchUnavailable).Err, errCapacity)

	// Act and assert: a higher ancestor's unrelated membership edge does not retry the missing file.
	require.NoError(t, os.Mkdir(filepath.Join(root, "unrelated"), 0o700))
	dispatchDarwinGuard(t, s, root)
	require.Nil(t, s.outgoing[target.ID])

	// Act and assert: unrelated activity in the direct parent leaves the absent leaf covered and quiet.
	require.NoError(t, os.Mkdir(filepath.Join(parent, "sibling"), 0o700))
	dispatchDarwinGuard(t, s, parent)
	require.Nil(t, s.outgoing[target.ID])

	// Act and assert: a real direct-parent edge arms the new file but cannot resolve an unchanged budget.
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	dispatchDarwinGuard(t, s, parent)
	assertDarwinSignal(t, s, target, liveworkspace.WatchLoss)
	assertDarwinSignal(t, s, target, liveworkspace.WatchReady)
	dispatchDarwinGuard(t, capped, parent)
	require.Nil(t, capped.outgoing[cappedTarget.ID])
}

// TestDarwinFailedAncestorFreesSuffix verifies inaccessible suffix descriptors can be reused immediately.
func TestDarwinFailedAncestorFreesSuffix(t *testing.T) {
	t.Parallel()
	// Arrange a file and an alternate directory that needs the same suffix descriptor budget.
	root := physicalTemp(t)
	parent := filepath.Join(root, "parent")
	file := filepath.Join(parent, "nested", "file")
	alternate := filepath.Join(root, "alternate", "nested", "directory")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	require.NoError(t, os.MkdirAll(alternate, 0o700))
	s := darwinOwner(t, Config{
		LinuxDirectories:  0,
		DarwinStreams:     0,
		DarwinDescriptors: len(ancestors(file)),
	})
	target := watchTarget(file, liveworkspace.WatchModeNarrowFile)
	applyDarwin(s, target)
	assertDarwinSignal(t, s, target, liveworkspace.WatchReady)

	// Act: move the ancestor out of its guarded name and reconcile the native edge.
	require.NoError(t, os.Rename(parent, filepath.Join(root, "moved")))
	dispatchDarwinGuard(t, s, root)
	assertDarwinSignal(t, s, target, liveworkspace.WatchLoss)
	require.Equal(t, parent, assertDarwinSignal(t, s, target, liveworkspace.WatchUnavailable).Unresolved)

	// Assert the unavailable target does not keep its unreachable suffix charged against the budget.
	other := watchTarget(alternate, liveworkspace.WatchModeNarrowDir)
	applyDarwin(s, other)
	assertDarwinSignal(t, s, other, liveworkspace.WatchReady)
}

// TestDarwinPrunesBeforeInbox verifies ignored churn, shared policy changes and genuine loss at callback ingress.
func TestDarwinPrunesBeforeInbox(t *testing.T) {
	t.Parallel()
	// Arrange one Git-only consumer and a burst larger than the native path budget below an ignored directory.
	root := physicalTemp(t)
	s := darwinOwner(t, Config{})
	gitOnly := watchTarget(root, liveworkspace.WatchModeRecursive)
	gitOnly.SkipDir = func(rel string) bool { return rel == "node_modules" }
	applyDarwin(s, gitOnly)
	assertDarwinSignal(t, s, gitOnly, liveworkspace.WatchReady)
	ignored := filepath.Join(root, "node_modules", "nested")
	kept := filepath.Join(root, "Kept")
	burst := make([]string, 0, pathLimit+2)
	for i := range pathLimit + 1 {
		burst = append(burst, filepath.Join(ignored, fmt.Sprint(i)))
	}
	burst = append(burst, kept)

	// Act and assert: a skipped burst never displaces a real unskipped path.
	darwinCallbackPaths(t, s.platform.streams[root], burst, 0)
	s.platform.drain(s)
	signal := assertDarwinSignal(t, s, gitOnly, liveworkspace.WatchChanged)
	assertDarwinPrunedBurst(t, signal, root, kept)
	require.Nil(t, s.outgoing[gitOnly.ID])

	// Act and assert: a permissive peer restores delivery for paths it needs, without waking the Git-only consumer.
	peer := watchTarget(root, liveworkspace.WatchModeRecursive)
	peer.ID = "files"
	applyDarwin(s, peer)
	assertDarwinSignal(t, s, peer, liveworkspace.WatchReady)
	darwinCallbackPaths(t, s.platform.streams[root], burst[:1], 0)
	s.platform.drain(s)
	assertDarwinPrunedBurst(t, assertDarwinSignal(t, s, peer, liveworkspace.WatchChanged), root, burst[0])
	if s.outgoing[gitOnly.ID] != nil {
		require.Equal(t, []string{root}, assertDarwinSignal(t, s, gitOnly, liveworkspace.WatchChanged).Paths)
	}
	require.Nil(t, s.outgoing[gitOnly.ID])

	// Act and assert: release reinstates pruning, but a true native loss flag in a skipped subtree still wins.
	s.platform.release(peer.ID)
	delete(s.targets, peer.ID)
	darwinCallbackPaths(t, s.platform.streams[root], burst, 0)
	s.platform.drain(s)
	assertDarwinPrunedBurst(t, assertDarwinSignal(t, s, gitOnly, liveworkspace.WatchChanged), root, kept)
	require.Nil(t, s.outgoing[gitOnly.ID])
	darwinCallbackPaths(t, s.platform.streams[root], burst[:1], eventKernelDropped)
	s.platform.drain(s)
	require.ErrorContains(t, assertDarwinSignal(t, s, gitOnly, liveworkspace.WatchLoss).Err, "0x4")
}

// assertDarwinPrunedBurst allows a startup event for the fixture root but no other unexpected path.
func assertDarwinPrunedBurst(t *testing.T, signal liveworkspace.WatchSignal, root, kept string) {
	t.Helper()
	require.Contains(t, signal.Paths, kept)
	for _, path := range signal.Paths {
		require.Contains(t, []string{root, kept}, path)
	}
}

// darwinOwner runs real registrations and readers while letting tests control the topology drain boundary.
func darwinOwner(t *testing.T, config Config) *Service {
	t.Helper()
	s := &Service{
		mu:       sync.Mutex{},
		commands: nil,
		closed:   false,
		wake:     make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     nil,
		signals:  nil,
		closeErr: nil,
		platform: newPlatform(config),
		targets:  make(map[string]liveworkspace.WatchTarget),
		outgoing: make(map[string]*delivery),
	}
	t.Cleanup(func() { require.NoError(t, s.platform.close()) })
	return s
}

// applyDarwin handles one native registration while the fixture controls the topology owner.
func applyDarwin(s *Service, target liveworkspace.WatchTarget) {
	s.targets[target.ID] = target
	s.platform.apply(s, target)
}

// assertDarwinSignal checks the next observable notification for one interest and acknowledges it.
func assertDarwinSignal(t *testing.T, s *Service, target liveworkspace.WatchTarget,
	kind liveworkspace.WatchSignalKind,
) liveworkspace.WatchSignal {
	t.Helper()
	queue := s.outgoing[target.ID]
	require.NotNil(t, queue, "no signal for %s", target.ID)
	signal, ok := queue.next(target)
	require.True(t, ok, "no signal for %s", target.ID)
	require.Equal(t, target.Generation, signal.Generation)
	require.Equal(t, kind, signal.Kind, "%+v", signal)
	queue.sent(kind)
	if _, ok := queue.next(target); !ok {
		delete(s.outgoing, target.ID)
	}
	return signal
}

// awaitDarwinIngress observes actual native callback arrival without letting the owner drain its batch.
func awaitDarwinIngress(t *testing.T, s *Service, stream *fseStream, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		stream.inbox.mu.Lock()
		_, ready := stream.inbox.paths[path]
		stream.inbox.mu.Unlock()
		if ready {
			return
		}
		select {
		case <-s.wake:
		case <-ctx.Done():
			t.Fatalf("no native callback for %s", path)
		}
	}
}

// dispatchDarwinGuard isolates a membership edge at the named registered vnode.
func dispatchDarwinGuard(t *testing.T, s *Service, path string) {
	t.Helper()
	node := s.platform.nodes[path]
	require.NotNil(t, node)
	_, _ = s.platform.vnode.inbox.take()
	s.platform.vnode.inbox.push(uint64(node.fd), unix.NOTE_WRITE, nil)
	s.platform.drainVnodes(s)
}

// darwinCallbackPaths supplies deterministic native-spelling input through the live callback registry.
func darwinCallbackPaths(t *testing.T, stream *fseStream, paths []string, flag uint32) {
	t.Helper()
	native := make([]*byte, len(paths))
	flags := make([]uint32, len(paths))
	for i, path := range paths {
		name, err := unix.BytePtrFromString(path)
		require.NoError(t, err)
		native[i], flags[i] = name, flag
	}
	stream.api.receive(0, stream.key, uintptr(len(paths)), unsafe.Pointer(&native[0]), unsafe.Pointer(&flags[0]), nil)
}
