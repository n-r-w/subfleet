//go:build integration && linux

package fswatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestLinuxMoveIn observes a populated incoming branch and subsequent nested activity.
func TestLinuxMoveIn(t *testing.T) {
	t.Parallel()
	// Arrange a populated branch outside the watched root.
	base := physicalTemp(t)
	root, incoming := filepath.Join(base, "root"), filepath.Join(base, "incoming")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(incoming, "nested"), 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act: move the populated branch under the root and wait for its registration barrier.
	dest := filepath.Join(root, "dir")
	require.NoError(t, os.Rename(incoming, dest))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	file := filepath.Join(dest, "nested", "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert the watcher covered existing descendants of the incoming branch.
	awaitPath(t, s, target, file)
}

// TestLinuxAncestorMove verifies loss, clean rebind and a later write at the restored name.
func TestLinuxAncestorMove(t *testing.T) {
	t.Parallel()
	// Arrange a root below a movable ancestor.
	base := physicalTemp(t)
	parent := filepath.Join(base, "parent")
	root := filepath.Join(parent, "root")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "dir"), 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act: move the ancestor out of its watched name.
	elsewhere := filepath.Join(base, "moved")
	require.NoError(t, os.Rename(parent, elsewhere))

	// Assert coverage is lost and the unresolved path and OS error remain available.
	require.Error(t, awaitKind(t, s, target, liveworkspace.WatchLoss).Err)
	failed := awaitKind(t, s, target, liveworkspace.WatchUnavailable)
	require.Equal(t, parent, failed.Unresolved)
	require.ErrorIs(t, failed.Err, os.ErrNotExist)

	// Act: return the ancestor and issue a later independent write once registered.
	require.NoError(t, os.Rename(elsewhere, parent))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	file := filepath.Join(root, "dir", "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert the restored tree delivers later activity.
	awaitPath(t, s, target, file)
}

// TestLinuxRenameAtCapacity confirms retirement frees capacity before adding the new alias.
func TestLinuxRenameAtCapacity(t *testing.T) {
	t.Parallel()
	// Arrange exactly enough watch slots for the root, guards and child.
	root := physicalTemp(t)
	old, newer := filepath.Join(root, "old"), filepath.Join(root, "new")
	require.NoError(t, os.Mkdir(old, 0o700))
	s := startWatcher(t, Config{
		LinuxDirectories:  len(ancestors(root)) + 1,
		DarwinStreams:     0,
		DarwinDescriptors: 0,
	})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act: rename with no registration slots to spare.
	require.NoError(t, os.Rename(old, newer))
	awaitPath(t, s, target, newer)
	file := filepath.Join(newer, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert no second operation is needed to wake repair.
	awaitPath(t, s, target, file)
}

// TestLinuxCapacityAndNestedInterest verifies partial coverage and independent child lifetime.
func TestLinuxCapacityAndNestedInterest(t *testing.T) {
	t.Parallel()
	// Arrange a recursive root and a separately registered nested consumer.
	root := physicalTemp(t)
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	s := startWatcher(t, Config{
		LinuxDirectories:  len(ancestors(child)),
		DarwinStreams:     0,
		DarwinDescriptors: 0,
	})
	outer := watchTarget(root, liveworkspace.WatchModeRecursive)
	inner := watchTarget(child, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(outer))
	awaitKind(t, s, outer, liveworkspace.WatchReady)
	require.NoError(t, s.Apply(inner))
	awaitKind(t, s, inner, liveworkspace.WatchReady)

	// Act and assert: capacity exhaustion discloses the unresolved portion, not Ready.
	extra := filepath.Join(root, "extra")
	require.NoError(t, os.Mkdir(extra, 0o700))
	partial := awaitKind(t, s, outer, liveworkspace.WatchUnavailable)
	require.Equal(t, extra, partial.Unresolved)
	require.ErrorIs(t, partial.Err, errCapacity)

	// Act: release the outer interest, then use an independent narrow registration as a barrier.
	s.Release(outer.ID)
	barrier := watchTarget(root, liveworkspace.WatchModeNarrowDir)
	barrier.ID = "barrier"
	require.NoError(t, s.Apply(barrier))
	awaitKind(t, s, barrier, liveworkspace.WatchReady)
	file := filepath.Join(child, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert the nested interest still sees later activity.
	awaitPath(t, s, inner, file)
}

// TestLinuxPermissionRecovery checks that chmod failures are disclosed and repaired on restoration.
func TestLinuxPermissionRecovery(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged filesystem reader")
	}
	// Arrange a previously usable child and establish the native watch.
	root := physicalTemp(t)
	child := filepath.Join(root, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act and assert: deny enumeration and require a partial-coverage error.
	require.NoError(t, os.Chmod(child, 0))
	t.Cleanup(func() { _ = os.Chmod(child, 0o700) })
	partial := awaitKind(t, s, target, liveworkspace.WatchUnavailable)
	require.Equal(t, child, partial.Unresolved)
	require.ErrorIs(t, partial.Err, os.ErrPermission)

	// Act: restore permission and write after readiness.
	require.NoError(t, os.Chmod(child, 0o700))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	file := filepath.Join(child, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert the watched subtree is healthy again.
	awaitPath(t, s, target, file)
}

// TestLinuxDoesNotDescend verifies symlinks, .git data and explicit exclusions do not use directory slots.
func TestLinuxDoesNotDescend(t *testing.T) {
	t.Parallel()
	// Arrange one available slot for admitted descendants, with three excluded trees before it.
	base := physicalTemp(t)
	root, external := filepath.Join(base, "root"), filepath.Join(base, "external")
	git, excluded, admitted := filepath.Join(
		root,
		".git",
	), filepath.Join(
		root,
		"excluded",
	), filepath.Join(
		root,
		"source",
	)
	for _, path := range []string{git, excluded, admitted, external} {
		require.NoError(t, os.MkdirAll(path, 0o700))
	}
	require.NoError(t, os.Symlink(external, filepath.Join(root, "alias")))
	s := startWatcher(t, Config{
		LinuxDirectories:  len(ancestors(admitted)),
		DarwinStreams:     0,
		DarwinDescriptors: 0,
	})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	target.SkipDir = func(rel string) bool { return rel == "excluded" }

	// Act and assert: registration succeeds at the budget for only the admitted paths.
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	var ignored []string
	for _, dir := range []string{git, excluded, external} {
		file := filepath.Join(dir, "hidden")
		require.NoError(t, os.WriteFile(file, []byte("hidden"), 0o600))
		ignored = append(ignored, file)
	}
	file := filepath.Join(admitted, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		for _, path := range ignored {
			require.NotContains(t, signal.Paths, path)
		}
		return slices.Contains(signal.Paths, file)
	})
}

// TestLinuxPendingOverflow fills the real reader queue while topology is busy, then closes and restarts.
func TestLinuxPendingOverflow(t *testing.T) {
	t.Parallel()
	// Arrange an active source and hold its topology owner in a second target's exclusion predicate.
	root := physicalTemp(t)
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	s := startWatcher(t, Config{})
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	other := watchTarget(physicalTemp(t), liveworkspace.WatchModeRecursive)
	require.NoError(t, os.Mkdir(filepath.Join(other.Path, "child"), 0o700))
	entered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	t.Cleanup(release)
	other.SkipDir = func(string) bool {
		select {
		case <-entered:
		default:
			close(entered)
		}
		<-unblock
		return false
	}
	require.NoError(t, s.Apply(other))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("topology not blocked in registration")
	}

	// Act: saturate the independent reader while the owner cannot take a batch.
	for i := range pathLimit + 1 {
		require.NoError(t, os.WriteFile(filepath.Join(root, fmt.Sprintf("%05d", i)), nil, 0o600))
	}
	q := s.platform.source.inbox
	for {
		q.mu.Lock()
		loss := q.loss
		q.mu.Unlock()
		if loss != nil {
			break
		}
		select {
		case <-s.wake:
		case <-ctx.Done():
			t.Fatal("independent reader did not report overflow")
		}
	}
	poke(s.wake)
	release()

	// Assert out-of-band loss and recovery at the same generation.
	require.ErrorIs(t, awaitKind(t, s, target, liveworkspace.WatchLoss).Err, errPressure)
	awaitKind(t, s, target, liveworkspace.WatchReady)
	file := filepath.Join(root, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))
	awaitPath(t, s, target, file)

	// Act and assert: stop with undrained consumer work, then observe later activity on a new watcher.
	require.NoError(t, os.WriteFile(file, []byte("pending"), 0o600))
	require.NoError(t, s.Close())
	_, open := <-s.Signals()
	require.False(t, open)
	fresh := startWatcher(t, Config{})
	require.NoError(t, fresh.Apply(target))
	awaitKind(t, fresh, target, liveworkspace.WatchReady)
	require.NoError(t, os.WriteFile(file, []byte("restart"), 0o600))
	awaitPath(t, fresh, target, file)
}

// TestLinuxInstallationHints verifies changes during registration survive the ready transition.
func TestLinuxInstallationHints(t *testing.T) {
	t.Parallel()
	// Arrange a recursive install paused by its policy after registering the root.
	root := physicalTemp(t)
	require.NoError(t, os.Mkdir(filepath.Join(root, "dir"), 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	pause := sync.OnceFunc(func() {
		close(entered)
		<-resume
	})
	target.SkipDir = func(string) bool {
		pause()
		return false
	}
	require.NoError(t, s.Apply(target))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("root registration never reached the directory policy")
	}

	// Act: write to the armed root before registration can finish.
	file := filepath.Join(root, "during-install")
	require.NoError(t, os.WriteFile(file, []byte("during install"), 0o600))
	release()

	// Assert both readiness and the independently buffered path hint are delivered.
	awaitKind(t, s, target, liveworkspace.WatchReady)
	awaitPath(t, s, target, file)
}

// TestLinuxRejectsNonFile verifies a narrow file target does not accept a directory or symlink.
func TestLinuxRejectsNonFile(t *testing.T) {
	t.Parallel()
	// Arrange a directory in place of a requested file.
	root := physicalTemp(t)
	path := filepath.Join(root, "not-a-file")
	require.NoError(t, os.Mkdir(path, 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(path, liveworkspace.WatchModeNarrowFile)

	// Act and assert: an existing unsupported entry is unavailable, rather than Ready.
	require.NoError(t, s.Apply(target))
	unavailable := awaitKind(t, s, target, liveworkspace.WatchUnavailable)
	require.ErrorIs(t, unavailable.Err, os.ErrInvalid)
	require.Equal(t, path, unavailable.Unresolved)
}
