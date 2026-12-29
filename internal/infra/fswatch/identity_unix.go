//go:build linux || darwin

package fswatch

import (
	"io/fs"

	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// physicalID returns the identity of the entry, not a symlink destination.
func physicalID(path string) (liveworkspace.PhysicalID, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return liveworkspace.PhysicalID{}, &fs.PathError{
			Op:   lstatOp,
			Path: path,
			Err:  err,
		}
	}
	return statIdentity(stat), nil
}

// lstatOp labels native metadata errors.
const lstatOp = "lstat"

// statIdentity translates native identifiers while preserving the device bit pattern.
func statIdentity(stat unix.Stat_t) liveworkspace.PhysicalID {
	return liveworkspace.PhysicalID{
		Dev:   deviceID(stat.Dev),
		Ino:   stat.Ino,
		Valid: true,
	}
}

// entry checks the expected type without following a final symlink. A type mismatch retains the observed identity.
func entry(path string, directory bool) (liveworkspace.PhysicalID, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return liveworkspace.PhysicalID{}, &fs.PathError{
			Op:   lstatOp,
			Path: path,
			Err:  err,
		}
	}
	kind := stat.Mode & unix.S_IFMT
	if (directory && kind != unix.S_IFDIR) || (!directory && kind != unix.S_IFREG) {
		return statIdentity(stat), &fs.PathError{
			Op:   lstatOp,
			Path: path,
			Err:  fs.ErrInvalid,
		}
	}
	return statIdentity(stat), nil
}
