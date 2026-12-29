//go:build integration && darwin

package fswatch

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestDarwinFSEventsLifecycle observes create, later write, rename and deletion with filesystem spelling.
func TestDarwinFSEventsLifecycle(t *testing.T) {
	t.Parallel()
	// Arrange a root with mixed case and a physical recursive stream.
	base := physicalTemp(t)
	root := filepath.Join(base, "MiXeD-Root")
	require.NoError(t, os.Mkdir(root, 0o700))
	if _, err := os.Stat(filepath.Join(base, "mixed-root")); err == nil {
		// Case-insensitive APFS still reports the physical spelling of descendant entries.
		root = filepath.Join(base, "mixed-root")
	}
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act and assert: create and separately write a mixed-case file.
	first := filepath.Join(root, "MiXeD-Entry")
	require.NoError(t, os.WriteFile(first, []byte("create"), 0o600))
	awaitPath(t, s, target, first)
	require.NoError(t, os.WriteFile(first, []byte("write"), 0o600))
	awaitPath(t, s, target, first)

	// Act and assert: rename, then delete under the reported spelling.
	newer := filepath.Join(root, "New-Name")
	require.NoError(t, os.Rename(first, newer))
	awaitPath(t, s, target, newer)
	require.NoError(t, os.Remove(newer))
	awaitPath(t, s, target, newer)
}

// TestDarwinCutoverAndChurn exercises overlapping streams, GC and rapid generation changes at the stream cap.
func TestDarwinCutoverAndChurn(t *testing.T) {
	t.Parallel()
	// Arrange one recursive stream slot and a mutable physical target.
	base := physicalTemp(t)
	root, next := filepath.Join(base, "First"), filepath.Join(base, "Second")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.Mkdir(next, 0o700))
	s := startWatcher(t, Config{
		LinuxDirectories:  0,
		DarwinStreams:     1,
		DarwinDescriptors: 0,
	})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	for iteration := range 12 {
		// Act: stage writes against the retiring source, switch scope, and force a GC near cutover.
		oldFile := filepath.Join(target.Path, fmt.Sprintf("retiring-%d", iteration))
		require.NoError(t, os.WriteFile(oldFile, []byte("retiring"), 0o600))
		target.Path, next = next, target.Path
		target.Generation++
		require.NoError(t, s.Apply(target))
		runtime.GC()
		awaitKind(t, s, target, liveworkspace.WatchReady)

		// Assert a write on the new stream survives and obsolete paths do not cross the cutover.
		file := filepath.Join(target.Path, fmt.Sprintf("active-%d", iteration))
		require.NoError(t, os.WriteFile(file, []byte("active"), 0o600))
		awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
			require.NotContains(t, signal.Paths, oldFile)
			return slices.Contains(signal.Paths, file)
		})
	}

	// Act and assert: detach while callbacks may still be pending, then restart independently.
	require.NoError(t, os.WriteFile(filepath.Join(target.Path, "pending"), nil, 0o600))
	s.Release(target.ID)
	runtime.GC()
	require.NoError(t, s.Close())
	_, open := <-s.Signals()
	require.False(t, open)
	fresh := startWatcher(t, Config{})
	require.NoError(t, fresh.Apply(target))
	awaitKind(t, fresh, target, liveworkspace.WatchReady)
	file := filepath.Join(target.Path, "restart")
	require.NoError(t, os.WriteFile(file, []byte("restart"), 0o600))
	awaitPath(t, fresh, target, file)
}

// TestDarwinNarrowHost uses exactly enough descriptors for the root and guards, with no recursive stream.
func TestDarwinNarrowHost(t *testing.T) {
	t.Parallel()
	// Arrange a Host directory with nested entries and no spare vnode registrations.
	root := physicalTemp(t)
	deep := filepath.Join(root, "branch", "nested", "deep")
	require.NoError(t, os.MkdirAll(deep, 0o700))
	s := startWatcher(t, Config{
		LinuxDirectories:  0,
		DarwinStreams:     1,
		DarwinDescriptors: len(ancestors(root)),
	})
	target := watchTarget(root, liveworkspace.WatchModeNarrowDir)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act: write deep in the branch, then change membership of the watched directory.
	hidden := filepath.Join(deep, "deep-file")
	require.NoError(t, os.WriteFile(hidden, []byte("deep"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(root, "new-member"), 0o700))

	// Assert: only the watched directory reports a hint; no FSEvents stream is registered for Host.
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		require.NotEqual(t, liveworkspace.WatchUnavailable, signal.Kind)
		require.NotContains(t, signal.Paths, hidden)
		return slices.Contains(signal.Paths, root)
	})
	require.Zero(t, darwinStreamKey(t, root))

	// Act and assert: a competing narrow descriptor cannot be admitted at this budget.
	extra := watchTarget(deep, liveworkspace.WatchModeNarrowDir)
	require.NoError(t, s.Apply(extra))
	failed := awaitKind(t, s, extra, liveworkspace.WatchUnavailable)
	require.Equal(t, filepath.Join(root, "branch"), failed.Unresolved)
	require.ErrorIs(t, failed.Err, errCapacity)
}

// TestDarwinRootDeletion verifies root loss and subsequent observation after a new inode appears.
func TestDarwinRootDeletion(t *testing.T) {
	t.Parallel()
	// Arrange two independent targets using the recursive and the narrow primitive.
	for _, mode := range []liveworkspace.WatchMode{liveworkspace.WatchModeRecursive, liveworkspace.WatchModeNarrowDir} {
		root := filepath.Join(physicalTemp(t), "root")
		require.NoError(t, os.Mkdir(root, 0o700))
		s := startWatcher(t, Config{})
		target := watchTarget(root, mode)
		require.NoError(t, s.Apply(target))
		awaitKind(t, s, target, liveworkspace.WatchReady)

		// Act and assert: deleting the watched root reports loss, not an empty healthy root.
		require.NoError(t, os.Remove(root))
		require.Error(t, awaitKind(t, s, target, liveworkspace.WatchLoss).Err)
		require.ErrorIs(t, awaitKind(t, s, target, liveworkspace.WatchUnavailable).Err, os.ErrNotExist)

		// Act and assert: restore the root and observe fresh membership.
		require.NoError(t, os.Mkdir(root, 0o700))
		awaitKind(t, s, target, liveworkspace.WatchReady)
		file := filepath.Join(root, "after")
		require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))
		if mode == liveworkspace.WatchModeNarrowDir {
			file = root
		}
		awaitPath(t, s, target, file)
	}
}

// TestDarwinPathlessLoss exercises loss injection through the live callback registry without a path array.
func TestDarwinPathlessLoss(t *testing.T) {
	t.Parallel()
	// Arrange an active stream and retrieve its native callback context identifier.
	root := physicalTemp(t)
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	api, err := loadFSE()
	require.NoError(t, err)
	for _, mask := range []uint32{
		eventMustScanSubDirs, eventUserDropped, eventKernelDropped,
		eventIDsWrapped, eventRootChanged, eventMount, eventUnmount,
	} {
		key := darwinStreamKey(t, root)
		require.NotZero(t, key)

		// Act: invoke native callback ingress with flags only.
		api.receive(0, key, 1, nil, unsafe.Pointer(&mask), nil)

		// Assert loss retains the original bit and a replacement stream has a distinct key.
		lost := awaitKind(t, s, target, liveworkspace.WatchLoss)
		require.EqualError(t, lost.Err, fmt.Sprintf(lossFlagsFormat, mask))
		awaitKind(t, s, target, liveworkspace.WatchReady)
		require.NotEqual(t, key, darwinStreamKey(t, root))
		api.receive(0, key, 1, nil, unsafe.Pointer(&mask), nil)

		// Act and assert: a later write reaches the new stream without loss leaking from the detached key.
		file := filepath.Join(root, fmt.Sprintf("after-%x", mask))
		require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))
		awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
			require.NotEqual(t, liveworkspace.WatchLoss, signal.Kind)
			return slices.Contains(signal.Paths, file)
		})
	}
}

// TestDarwinAbsentGitControl observes an optional Git control before and after it exists.
func TestDarwinAbsentGitControl(t *testing.T) {
	t.Parallel()
	// Arrange a repository without worktree-specific config.
	root := physicalTemp(t)
	runGit(t, root, "init", "-b", "main")
	path := filepath.Join(root, ".git", "config.worktree")
	require.NoFileExists(t, path)
	s := startWatcher(t, Config{})
	target := watchTarget(path, liveworkspace.WatchModeNarrowFile)

	// Act and assert: the parent provides a clean registration barrier without the leaf.
	require.NoError(t, s.Apply(target))
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		require.Equal(t, liveworkspace.WatchReady, signal.Kind, "%+v", signal)
		return true
	})

	// Act and assert: creation is visible and a subsequent in-place edit is independently delivered.
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	awaitPath(t, s, target, path)
	require.NoError(t, os.WriteFile(path, []byte("[core]\n\tfilemode = true\n"), 0o600))
	awaitPath(t, s, target, path)
}

// TestDarwinNarrowFileSystemAlias accepts /tmp but not a symlink introduced inside the watched tree.
func TestDarwinNarrowFileSystemAlias(t *testing.T) {
	t.Parallel()
	// Arrange a real file reached through /tmp and two unsupported project-local aliases.
	root, err := os.MkdirTemp("/tmp", "subfleet-watch-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(root)) })
	path := filepath.Join(root, "file")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	leaf, branch := filepath.Join(root, "leaf"), filepath.Join(root, "branch")
	require.NoError(t, os.Symlink(path, leaf))
	require.NoError(t, os.Symlink(root, branch))
	s := startWatcher(t, Config{})
	target := watchTarget(path, liveworkspace.WatchModeNarrowFile)

	// Act and assert: the system alias reaches readiness and real writes produce a physical path hint.
	require.NoError(t, s.Apply(target))
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		require.Equal(t, liveworkspace.WatchReady, signal.Kind, "%+v", signal)
		return true
	})
	physical, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("edit"), 0o600))
	awaitPath(t, s, target, physical)

	// Act and assert: lexical leaf and branch symlinks are still rejected at the offending component.
	for request, unresolved := range map[string]string{leaf: leaf, filepath.Join(branch, "file"): branch} {
		alias := watchTarget(request, liveworkspace.WatchModeNarrowFile)
		require.NoError(t, s.Apply(alias))
		signal := awaitKind(t, s, alias, liveworkspace.WatchUnavailable)
		require.ErrorIs(t, signal.Err, os.ErrInvalid)
		require.Equal(t, filepath.Join(filepath.Dir(physical), filepath.Base(unresolved)), signal.Unresolved)
	}
}

// darwinStreamKey inspects the active native registrations under their real callback lock.
func darwinStreamKey(t *testing.T, path string) uintptr {
	t.Helper()
	api, err := loadFSE()
	require.NoError(t, err)
	api.mu.Lock()
	defer api.mu.Unlock()
	for key, stream := range api.streams {
		if stream.real == path {
			return key
		}
	}
	return 0
}
