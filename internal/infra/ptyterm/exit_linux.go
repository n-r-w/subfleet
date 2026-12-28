package ptyterm

import (
	"errors"

	"golang.org/x/sys/unix"
)

// observeExit waits for the leader to exit but keeps its PID reserved until Cmd.Wait.
func observeExit(pid int) error {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
