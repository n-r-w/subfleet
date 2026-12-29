//go:build !integration && linux

package fswatch

import (
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/stretchr/testify/require"
)

// TestLinuxRootEventName verifies fsnotify's root-child spelling coalesces with the canonical path.
func TestLinuxRootEventName(t *testing.T) {
	t.Parallel()
	// Arrange a source inbox with no native filesystem dependency.
	source := &linuxSource{
		watcher: nil,
		inbox:   newInbox[string, fsnotify.Op](make(chan struct{}, 1)),
		done:    nil,
	}

	// Act: ingest the two spellings before the owner processes them.
	source.enqueue(fsnotify.Event{Name: "//workspace", Op: fsnotify.Create})
	source.enqueue(fsnotify.Event{Name: "/workspace", Op: fsnotify.Chmod})

	// Assert there is one event for the canonical guard path, retaining both operations.
	paths, err := source.inbox.take()
	require.NoError(t, err)
	require.Equal(t, map[string]fsnotify.Op{"/workspace": fsnotify.Create | fsnotify.Chmod}, paths)
}
