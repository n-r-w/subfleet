//go:build linux || darwin

package fswatch

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

// lstatOp labels native metadata errors.
const lstatOp = "lstat"

// physicalIdentity distinguishes entries even when they occupy the same pathname.
type physicalIdentity struct {
	// dev identifies the filesystem device.
	dev uint64
	// ino identifies the entry on that device.
	ino uint64
}

// statIdentity translates native identifiers while preserving the device bit pattern.
func statIdentity(stat unix.Stat_t) physicalIdentity {
	return physicalIdentity{
		dev: deviceID(stat.Dev),
		ino: stat.Ino,
	}
}

// entry checks the expected type without following a final symlink. A type mismatch retains the observed identity.
func entry(path string, directory bool) (physicalIdentity, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return physicalIdentity{}, &fs.PathError{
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
