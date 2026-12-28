package ptyterm

import (
	"errors"

	"golang.org/x/sys/unix"
)

// observeExit watches the leader without consuming its wait status.
func observeExit(pid int) error {
	fd, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	unix.CloseOnExec(fd)
	var watch unix.Kevent_t
	unix.SetKevent(&watch, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	watch.Fflags = unix.NOTE_EXIT
	for {
		_, err = unix.Kevent(fd, []unix.Kevent_t{watch}, nil, nil)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if errors.Is(err, unix.ESRCH) {
		return nil
	} // Already exited, but not reaped by us.
	if err != nil {
		return err
	}
	var event [1]unix.Kevent_t
	for {
		_, err = unix.Kevent(fd, nil, event[:], nil)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
