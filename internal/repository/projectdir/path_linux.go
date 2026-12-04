package projectdir

import (
	"os"
	"strconv"
	"syscall"
)

// openPath is Linux O_PATH, the lookup-only mode omitted by syscall on some architectures.
const openPath = 0x200000

// directoryOpenFlags follows symlinks without requiring read access to the selected directory.
const directoryOpenFlags = openPath | syscall.O_DIRECTORY

// directoryPath gets the kernel path for the opened directory, not the spelling used at open.
func directoryPath(dir *os.File) (string, error) {
	const procDescriptors = "/proc/self/fd/"
	return os.Readlink(procDescriptors + strconv.FormatUint(uint64(dir.Fd()), 10))
}
