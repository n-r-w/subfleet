// Package liveworkspace owns the contracts for live workspace observation.
package liveworkspace

//go:generate go tool mockgen -source=watcher_interfaces.go -destination=watcher_interfaces_mock_test.go -package=liveworkspace -build_constraint=!integration

// NativeWatcher observes physical targets; hints are not a filesystem journal.
type NativeWatcher interface {
	// Apply submits a target for asynchronous registration. The most recent generation wins.
	// Resubmitting the current generation reconciles the existing binding.
	Apply(WatchTarget) error
	// Release forgets a target and retires registrations no other target uses.
	Release(id string)
	// Signals delivers coalesced hints and registration outcomes without backpressuring native readers.
	Signals() <-chan WatchSignal
	// PhysicalID identifies the current physical entry without following a final symlink.
	PhysicalID(path string) (PhysicalID, error)
	// Close stops observation and closes Signals.
	Close() error
}

// WatchMode describes the extent of native registration.
type WatchMode uint8

const (
	// WatchModeRecursive observes a directory tree.
	WatchModeRecursive WatchMode = iota + 1
	// WatchModeNarrowDir observes a single directory without walking descendants.
	WatchModeNarrowDir
	// WatchModeNarrowFile observes a single file across atomic replacement.
	WatchModeNarrowFile
)

// WatchTarget binds one logical interest to an absolute, physical path.
type WatchTarget struct {
	// ID identifies the interest for replacement and release.
	ID string
	// Generation increases when the binding or observation policy changes.
	Generation uint64
	// Mode selects the registration extent.
	Mode WatchMode
	// Path is the physical path to observe.
	Path string
	// SkipDir optionally prunes a root-relative directory and its descendants. It must be pure and nonblocking.
	SkipDir func(relPath string) bool
}

// WatchSignalKind distinguishes hints from registration and coverage outcomes.
type WatchSignalKind uint8

const (
	// WatchReady is a registration barrier; reconcile with a fresh read.
	WatchReady WatchSignalKind = iota + 1
	// WatchChanged reports coalesced physical path hints.
	WatchChanged
	// WatchLoss means events or a binding may have been lost; reconcile on recovery.
	WatchLoss
	// WatchUnavailable means some or all of a target is not registered.
	WatchUnavailable
)

// WatchSignal is scoped to the named target generation.
type WatchSignal struct {
	// ID identifies the affected target.
	ID string
	// Generation identifies the affected binding.
	Generation uint64
	// Kind describes the outcome.
	Kind WatchSignalKind
	// Paths contains physical hints for WatchChanged.
	Paths []string
	// Unresolved identifies an unregistered portion of the target for WatchUnavailable.
	Unresolved string
	// Err preserves the original cause of loss or failed coverage.
	Err error
}

// PhysicalID describes a filesystem entry independently of its pathname.
type PhysicalID struct {
	// Dev is the device identity.
	Dev uint64
	// Ino is the inode identity within Dev.
	Ino uint64
	// Valid indicates that the platform supplied both components.
	Valid bool
}
