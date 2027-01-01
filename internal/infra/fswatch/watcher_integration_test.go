//go:build integration && (darwin || linux)

package fswatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestRecursiveRecovery verifies that a newly populated replacement is watched after topology changes.
func TestRecursiveRecovery(t *testing.T) {
	t.Parallel()
	// Arrange a root with an initially empty watched child.
	root := physicalTemp(t)
	child := filepath.Join(root, "dir")
	require.NoError(t, os.Mkdir(child, 0o700))
	s := startWatcher(t, Config{})
	target := watchTarget(root, liveworkspace.WatchModeRecursive)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act: replace the child without waiting between removal and recreation.
	require.NoError(t, os.Remove(child))
	require.NoError(t, os.Mkdir(child, 0o700))

	// Assert coverage inside the replacement. The first child hint may describe
	// removal, so probe again on each child hint until the probe itself is observed.
	probe := filepath.Join(child, "probe")
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		if signal.Kind != liveworkspace.WatchChanged {
			return false
		}
		if slices.Contains(signal.Paths, probe) {
			return true
		}
		if slices.Contains(signal.Paths, child) {
			require.NoError(t, os.WriteFile(probe, []byte("probe"), 0o600))
		}
		return false
	})

	// Act: write a distinct file once after observing the probe.
	file := filepath.Join(child, "after")
	require.NoError(t, os.WriteFile(file, []byte("after"), 0o600))

	// Assert a later independent write is delivered.
	awaitPath(t, s, target, file)
}

// TestAtomicSave verifies narrow file observation through a new inode and a later write.
func TestAtomicSave(t *testing.T) {
	t.Parallel()
	// Arrange an existing file and its replacement.
	root := physicalTemp(t)
	path, replacement := filepath.Join(root, "file"), filepath.Join(root, "next")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	require.NoError(t, os.WriteFile(replacement, []byte("replacement"), 0o600))
	s := startWatcher(t, Config{})
	target := watchTarget(path, liveworkspace.WatchModeNarrowFile)
	require.NoError(t, s.Apply(target))
	awaitKind(t, s, target, liveworkspace.WatchReady)

	// Act and assert: an atomic save changes identity and sends a hint for the viewed path.
	before, err := os.Lstat(path)
	require.NoError(t, err)
	require.NoError(t, os.Rename(replacement, path))
	awaitPath(t, s, target, path)
	after, err := os.Lstat(path)
	require.NoError(t, err)
	require.False(t, os.SameFile(before, after))

	// Act and assert: a later direct write still sends a hint.
	require.NoError(t, os.WriteFile(path, []byte("after"), 0o600))
	awaitPath(t, s, target, path)
}

// physicalTemp returns the canonical test directory (not the /var alias on macOS).
func physicalTemp(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return path
}

// startWatcher creates a watcher and ensures native resources are closed.
func startWatcher(t *testing.T, config Config) *Service {
	t.Helper()
	s := New(config)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	return s
}

// watchTarget builds a single test interest with default policy.
func watchTarget(path string, mode liveworkspace.WatchMode) liveworkspace.WatchTarget {
	return liveworkspace.WatchTarget{
		ID:         path,
		Generation: 1,
		Mode:       mode,
		Path:       path,
		SkipDir:    nil,
	}
}

// awaitKind waits for a signal from the requested generation.
func awaitKind(t *testing.T, s *Service, target liveworkspace.WatchTarget,
	kind liveworkspace.WatchSignalKind,
) liveworkspace.WatchSignal {
	t.Helper()
	return awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool { return signal.Kind == kind })
}

// awaitPath waits for the specified physical path hint.
func awaitPath(t *testing.T, s *Service, target liveworkspace.WatchTarget, path string) {
	t.Helper()
	awaitSignal(t, s, target, func(signal liveworkspace.WatchSignal) bool {
		return signal.Kind == liveworkspace.WatchChanged && slices.Contains(signal.Paths, path)
	})
}

// awaitSignal waits on actual notifications, not a timed readiness guess.
func awaitSignal(t *testing.T, s *Service, target liveworkspace.WatchTarget,
	match func(liveworkspace.WatchSignal) bool,
) liveworkspace.WatchSignal {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		select {
		case signal, ok := <-s.Signals():
			require.True(t, ok, "signal stream closed")
			if signal.ID == target.ID && signal.Generation == target.Generation {
				if match(signal) {
					return signal
				}
				t.Logf("waiting for signal for %s; got %+v", target.ID, signal)
			}
		case <-ctx.Done():
			t.Fatalf("no matching signal for %s generation %d: %v", target.ID, target.Generation, ctx.Err())
		}
	}
}
