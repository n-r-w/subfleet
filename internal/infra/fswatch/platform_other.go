//go:build !linux && !darwin

package fswatch

import (
	"errors"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// errUnsupported is the native coverage failure on platforms without an adapter.
var errUnsupported = errors.New("native filesystem monitoring is not supported on this platform")

// platform provides a clean unavailable result on unsupported platforms.
type platform struct{}

// newPlatform constructs the unavailable adapter.
func newPlatform(Config) *platform { return &platform{} }

// apply reports the unsupported path to the requesting interest.
func (platform *platform) apply(s *Service, target liveworkspace.WatchTarget) {
	s.note(target, liveworkspace.WatchUnavailable, target.Path, errUnsupported)
}

// release has no native resources to retire.
func (platform *platform) release(string) {}

// drain has no native input.
func (platform *platform) drain(*Service) {}

// close has no native resources to release.
func (platform *platform) close() error { return nil }

// physicalID reports that native identity is not supported.
func physicalID(string) (liveworkspace.PhysicalID, error) {
	return liveworkspace.PhysicalID{}, errUnsupported
}
