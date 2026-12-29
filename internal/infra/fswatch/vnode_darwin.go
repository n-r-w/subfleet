package fswatch

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// Native vnode events and private kqueue wake token.
const (
	vnodeNotes = unix.NOTE_WRITE | unix.NOTE_RENAME | unix.NOTE_DELETE | unix.NOTE_REVOKE | unix.NOTE_ATTRIB
	stopIdent  = 1
	vnodePage  = 64
	vnodeOp    = "vnode"
)

// vnodeSource drains one kqueue independently of registration and consumers.
type vnodeSource struct {
	// fd is the kqueue descriptor.
	fd    int
	inbox *inbox[uint64, uint32]
	// done closes when the reader stops.
	done chan struct{}
}

// openVnodeSource registers an EVFILT_USER control event to wake a blocked reader on shutdown.
func openVnodeSource(wake chan<- struct{}) (*vnodeSource, error) {
	fd, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	control := unix.Kevent_t{
		Ident: stopIdent, Filter: unix.EVFILT_USER, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: 0, Data: 0, Udata: nil,
	}
	if _, ctlErr := unix.Kevent(fd, []unix.Kevent_t{control}, nil, nil); ctlErr != nil {
		return nil, errors.Join(ctlErr, unix.Close(fd))
	}
	s := &vnodeSource{
		fd:    fd,
		inbox: newInbox[uint64, uint32](wake),
		done:  make(chan struct{}),
	}
	go s.read()
	return s, nil
}

// read copies vnode edges without waiting for the topology owner.
func (s *vnodeSource) read() {
	defer close(s.done)
	var events [vnodePage]unix.Kevent_t
	for {
		n, err := unix.Kevent(s.fd, nil, events[:], nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			s.inbox.push(0, 0, err)
			return
		}
		for _, ev := range events[:n] {
			if ev.Filter == unix.EVFILT_USER {
				return
			}
			if ev.Flags&unix.EV_ERROR != 0 {
				// EV_ERROR's Data is a positive Darwin errno.
				s.inbox.push(0, 0, unix.Errno(ev.Data)) //nolint:gosec // Kernel-supplied errno fits uintptr.
			} else {
				s.inbox.push(ev.Ident, ev.Fflags, nil)
			}
		}
	}
}

// watch opens one vnode without following symlinks or opening any descendants.
func (s *vnodeSource) watch(path string, directory bool, expected liveworkspace.PhysicalID) (*darwinNode, error) {
	flags := unix.O_EVTONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	if directory {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Open(path, flags, 0)
	if err != nil {
		return nil, &fs.PathError{
			Op:   vnodeOp,
			Path: path,
			Err:  err,
		}
	}
	node, err := s.register(fd, path, directory, expected)
	if err != nil {
		return nil, errors.Join(err, unix.Close(fd))
	}
	return node, nil
}

// register validates the open vnode and its current pathname binding around registration.
func (s *vnodeSource) register(
	fd int,
	path string,
	directory bool,
	expected liveworkspace.PhysicalID,
) (*darwinNode, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return nil, &fs.PathError{
			Op:   vnodeOp,
			Path: path,
			Err:  err,
		}
	}
	if statIdentity(stat) != expected {
		return nil, errBinding
	}
	var event unix.Kevent_t
	unix.SetKevent(&event, fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
	event.Fflags = vnodeNotes
	if _, err := unix.Kevent(s.fd, []unix.Kevent_t{event}, nil, nil); err != nil {
		return nil, &fs.PathError{
			Op:   vnodeOp,
			Path: path,
			Err:  err,
		}
	}
	if after, err := entry(path, directory); err != nil || after != expected {
		return nil, errors.Join(errBinding, err)
	}
	return &darwinNode{
		fd:       fd,
		identity: expected,
		users:    make(map[string]struct{}),
	}, nil
}

// close wakes and joins the source before releasing the kqueue descriptor.
func (s *vnodeSource) close() error {
	control := unix.Kevent_t{
		Ident: stopIdent, Filter: unix.EVFILT_USER, Flags: 0, Fflags: unix.NOTE_TRIGGER, Data: 0, Udata: nil,
	}
	for {
		_, err := unix.Kevent(s.fd, []unix.Kevent_t{control}, nil, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return errors.Join(err, unix.Close(s.fd))
		}
		<-s.done
		return unix.Close(s.fd)
	}
}

// darwinNode owns a narrow descriptor and the set of consumers using it.
type darwinNode struct {
	// fd is the O_EVTONLY file descriptor.
	fd int
	// identity fences replacements at the same path.
	identity liveworkspace.PhysicalID
	// users is the reference set (its size is the reference count).
	users map[string]struct{}
}
