//go:build integration && linux

package fswatch

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestLinuxBatchedSymlinkReplacement verifies an orphaned child cannot claim the last slot through a symlink.
func TestLinuxBatchedSymlinkReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a full registration budget and pause the owner after arming a separate root.
	base := physicalTemp(t)
	root, external, other := filepath.Join(base, "root"), filepath.Join(base, "external"), filepath.Join(base, "other")
	parent := filepath.Join(root, "parent")
	for _, path := range []string{parent, filepath.Join(external, "child"), filepath.Join(other, "pause")} {
		require.NoError(t, os.MkdirAll(path, 0o700))
	}
	s := startWatcher(t, Config{
		LinuxDirectories:  len(ancestors(root)) + 2,
		DarwinStreams:     0,
		DarwinDescriptors: 0,
	})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	pause := sync.OnceFunc(func() {
		close(entered)
		<-resume
	})
	blocker := watchTarget(other, liveworkspace.WatchModeRecursive)
	blocker.SkipDir = func(string) bool { pause(); return true }
	require.NoError(t, s.Apply(blocker))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("owner did not reach the paused registration")
	}

	// Act: queue an old child hint and replace its parent with a link to a namesake outside the tree.
	child := filepath.Join(parent, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	require.NoError(t, os.Rename(parent, filepath.Join(base, "moved")))
	require.NoError(t, os.Symlink(external, parent))
	q := s.platform.source.inbox
	for {
		q.mu.Lock()
		ready := q.paths[child] != 0 && q.paths[parent] != 0
		q.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-s.wake:
		case <-ctx.Done():
			t.Fatal("reader did not queue both topology hints")
		}
	}
	poke(s.wake)
	release()
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Assert the slot retired from the old parent is available for a legitimate sibling and its later writes.
	sibling := filepath.Join(root, "sibling")
	require.NoError(t, os.Mkdir(sibling, 0o700))
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		require.NotEqual(t, liveworkspace.WatchUnavailable, signal.Kind)
		return signal.Kind == liveworkspace.WatchReady
	})
	file := filepath.Join(sibling, "after")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	awaitPath(t, s, target, file)
}
