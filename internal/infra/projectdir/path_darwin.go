package projectdir

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// directoryOpenFlags is Darwin O_SEARCH, which opens a directory without asking for read permissions.
const directoryOpenFlags = 0x40000000 | syscall.O_DIRECTORY

// publishDirectory atomically installs a prepared sibling only if the destination is absent.
func publishDirectory(stage, path string) error {
	return unix.RenamexNp(stage, path, unix.RENAME_EXCL)
}

// directoryPath obtains the vnode's physical spelling using the directory descriptor.
func directoryPath(dir *os.File) (string, error) {
	const maxPathLen = 1024 // F_GETPATH requires a buffer of MAXPATHLEN bytes on Darwin.
	var path [maxPathLen]byte
	//nolint:gosec // G103: F_GETPATH writes into the fixed-size path buffer and uses it only during this call.
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, dir.Fd(), syscall.F_GETPATH, uintptr(unsafe.Pointer(&path[0])))
	if errno != 0 {
		return "", errno
	}
	physical, _, _ := bytes.Cut(path[:], []byte{0})
	return string(physical), nil
}
