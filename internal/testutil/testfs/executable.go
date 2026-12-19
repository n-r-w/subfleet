// Package testfs provides filesystem helpers shared by integration and end-to-end tests.
package testfs

import (
	"os"
	"syscall"
)

// executableMode grants owner read, write, and execute permissions for test fixture scripts.
const executableMode os.FileMode = 0o700

// WriteExecutable writes an executable test fixture while holding
// syscall.ForkLock for reading so no concurrent fork/exec in another goroutine
// can inherit the open writable file descriptor and trigger ETXTBSY on Linux.
func WriteExecutable(path string, data []byte) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()

	return os.WriteFile(path, data, executableMode)
}
