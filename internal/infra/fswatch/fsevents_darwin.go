// FSEvents interop adapted from ironpark/fswatch v0.6.0
// (14dc36333864be303c12b179b8e5d949ce2b7e30), Apache-2.0.
// Subfleet changed stream ownership, callback lifetime and batching, and path mapping.
// See THIRD_PARTY_NOTICES.md for the license and attribution.

package fswatch

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// Native stream options, event flags, and callback latency.
const (
	cfUTF8           = 0x08000100
	eventNow         = ^uint64(0)
	streamDelay      = 0.01
	createNoDefer    = 0x02
	createWatchRoot  = 0x04
	createFileEvents = 0x10

	eventMustScanSubDirs = 0x01
	eventUserDropped     = 0x02
	eventKernelDropped   = 0x04
	eventIDsWrapped      = 0x08
	eventRootChanged     = 0x20
	eventMount           = 0x40
	eventUnmount         = 0x80
	eventLoss            = eventMustScanSubDirs | eventUserDropped | eventKernelDropped | eventIDsWrapped |
		eventRootChanged | eventMount | eventUnmount
)

// Framework, symbol, and queue names used by the interop boundary.
const (
	coreServices           = "/System/Library/Frameworks/CoreServices.framework/CoreServices"
	coreFoundation         = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	libSystem              = "/usr/lib/libSystem.B.dylib"
	queueLabel             = "subfleet.fswatch"
	arrayCallbacksSymbol   = "kCFTypeArrayCallBacks"
	lossFlagsFormat        = "FSEvents reported loss or a topology change (flags %#x)"
	streamCreateSymbol     = "FSEventStreamCreate"
	streamQueueSymbol      = "FSEventStreamSetDispatchQueue"
	streamStartSymbol      = "FSEventStreamStart"
	streamStopSymbol       = "FSEventStreamStop"
	streamInvalidateSymbol = "FSEventStreamInvalidate"
	streamReleaseSymbol    = "FSEventStreamRelease"
	cfStringSymbol         = "CFStringCreateWithCString"
	cfArraySymbol          = "CFArrayCreate"
	cfReleaseSymbol        = "CFRelease"
	queueCreateSymbol      = "dispatch_queue_create"
	mallocSymbol           = "malloc"
	freeSymbol             = "free"
)

// errFSEPayload indicates malformed or missing callback data.
var errFSEPayload = errors.New("FSEvents callback did not supply path and flag arrays")

// loadFSE is shared for the lifetime of the process because purego callback slots cannot be freed.
//
//nolint:gochecknoglobals // The dispatch queue and purego trampoline are process-lifetime.
var loadFSE = sync.OnceValues(bindFSE)

// streamContext is FSEventStreamContext. FSEvents copies it; the only nonzero field is an integer key.
type streamContext struct {
	// version is zero for this ABI.
	version uintptr
	// info is an opaque key, never a pointer to Go state.
	info uintptr
	// callbacks are retain, release and copy-description; the integer key needs none.
	callbacks [3]uintptr
}

// fseAPI owns framework bindings and the process-lifetime callback registry.
type fseAPI struct {
	// create allocates a stream with fixed paths.
	create func(uintptr, uintptr, *streamContext, uintptr, uint64, float64, uint32) uintptr
	// setQueue routes callbacks to the dispatch queue.
	setQueue func(uintptr, uintptr)
	// start activates a stream.
	start func(uintptr) bool
	// stop deactivates a running stream.
	stop func(uintptr)
	// invalidate unschedules the stream.
	invalidate func(uintptr)
	// release releases the stream reference.
	release func(uintptr)
	// cfString creates a Core Foundation path string.
	cfString func(uintptr, string, uint32) uintptr
	// cfArray creates a Core Foundation array retaining its elements.
	cfArray func(uintptr, *uintptr, int, uintptr) uintptr
	// alloc allocates native memory for stream context.
	alloc func(uintptr) *streamContext
	// free releases the temporary stream context after FSEvents copies it.
	free func(*streamContext)
	// cfRelease releases temporary Core Foundation objects.
	cfRelease func(uintptr)
	// arrayCallbacks points to the framework's retain/release callbacks for array elements.
	arrayCallbacks uintptr
	// queue is the process-lifetime serial dispatch queue.
	queue uintptr
	// callback is the process-lifetime native trampoline.
	callback uintptr
	// mu protects lookup and in-flight registration against stream detachment.
	mu sync.Mutex
	// streams maps opaque keys to attached streams.
	streams map[uintptr]*fseStream
	// lastKey is monotonic; even stopped streams' keys are never reused.
	lastKey uintptr
}

// bindFSE loads and validates the audited system ABI once.
func bindFSE() (*fseAPI, error) {
	cs, err := purego.Dlopen(coreServices, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	cf, err := purego.Dlopen(coreFoundation, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	lib, err := purego.Dlopen(libSystem, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, err
	}
	api := &fseAPI{}
	var queueCreate func(label string, attr uintptr) uintptr
	// Resolve each symbol explicitly: RegisterLibFunc panics on a missing symbol.
	if bindErr := bindSymbols(cs, []fseSymbol{
		{dst: &api.create, name: streamCreateSymbol},
		{dst: &api.setQueue, name: streamQueueSymbol},
		{dst: &api.start, name: streamStartSymbol},
		{dst: &api.stop, name: streamStopSymbol},
		{dst: &api.invalidate, name: streamInvalidateSymbol},
		{dst: &api.release, name: streamReleaseSymbol},
	}); bindErr != nil {
		return nil, bindErr
	}
	if bindErr := bindSymbols(cf, []fseSymbol{
		{dst: &api.cfString, name: cfStringSymbol},
		{dst: &api.cfArray, name: cfArraySymbol},
		{dst: &api.cfRelease, name: cfReleaseSymbol},
	}); bindErr != nil {
		return nil, bindErr
	}
	if bindErr := bindSymbols(lib, []fseSymbol{
		{dst: &queueCreate, name: queueCreateSymbol},
		{dst: &api.alloc, name: mallocSymbol},
		{dst: &api.free, name: freeSymbol},
	}); bindErr != nil {
		return nil, bindErr
	}
	api.arrayCallbacks, err = purego.Dlsym(cf, arrayCallbacksSymbol)
	if err != nil {
		return nil, err
	}
	api.queue = queueCreate(queueLabel, 0)
	if api.queue == 0 {
		return nil, errors.New("dispatch_queue_create failed")
	}
	api.streams = make(map[uintptr]*fseStream)
	api.callback = purego.NewCallback(api.receive)
	return api, nil
}

// fseSymbol supplies a system function and its typed Go destination to purego.
type fseSymbol struct {
	// dst points to the typed function variable used by purego.
	dst any
	// name is the dynamic library symbol.
	name string
}

// bindSymbols attaches a checked set of system symbols to typed Go function variables.
func bindSymbols(lib uintptr, symbols []fseSymbol) error {
	for _, symbol := range symbols {
		address, err := purego.Dlsym(lib, symbol.name)
		if err != nil {
			return err
		}
		purego.RegisterFunc(symbol.dst, address)
	}
	return nil
}

// receive is the sole native callback. Register its in-flight reference before releasing the registry lock.
func (api *fseAPI) receive(_, key, count uintptr, paths, flags, _ unsafe.Pointer) {
	api.mu.Lock()
	stream := api.streams[key]
	if stream != nil {
		stream.inFlight.Add(1)
	}
	api.mu.Unlock()
	if stream != nil {
		defer stream.inFlight.Done()
		stream.copyEvents(count, paths, flags)
	}
}

// attach allocates a new opaque context key before native start.
func (api *fseAPI) attach(stream *fseStream) error {
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.lastKey == ^uintptr(0) {
		return errors.New("FSEvents context keys exhausted")
	}
	api.lastKey++
	stream.key = api.lastKey
	api.streams[stream.key] = stream
	return nil
}

// detach prevents any new callback from taking a reference to the stream.
func (api *fseAPI) detach(key uintptr) {
	api.mu.Lock()
	delete(api.streams, key)
	api.mu.Unlock()
}

// streamUsers maps logical consumers to their installed subtree policies; nil accepts all non-.git entries.
type streamUsers map[string]func(string) bool

// streamPruning is a callback-safe intersection of the active exclusion policies.
type streamPruning struct {
	// policies contains only non-nil predicates; an empty set permits all non-.git entries.
	policies []func(string) bool
}

// skips reports whether all subscribers exclude the native descendant from their observation scope.
func (p *streamPruning) skips(rel string) bool {
	if p == nil || len(p.policies) == 0 {
		return skipRelativeTree(rel, nil, false)
	}
	for _, skip := range p.policies {
		if !skipRelativeTree(rel, skip, false) {
			return false
		}
	}
	return true
}

// fseStream represents one start/stop lifetime and its own native buffer.
type fseStream struct {
	api   *fseAPI
	inbox *inbox[string, uint32]
	// inFlight counts callbacks already admitted by the registry.
	inFlight sync.WaitGroup
	// key is this lifetime's opaque context identifier.
	key uintptr
	// native owns a started FSEventStreamRef.
	native uintptr
	// real is the canonical spelling reported by the filesystem.
	real string
	// identity fences replacements at the requested pathname.
	identity liveworkspace.PhysicalID
	// users holds the active policies and is accessed only by the topology owner.
	users streamUsers
	// pruning publishes an immutable policy snapshot to the native callback.
	pruning atomic.Pointer[streamPruning]
}

// startFSE allocates, attaches and starts a stream before it can replace an old stream.
func startFSE(
	wake chan<- struct{},
	path string,
	identity liveworkspace.PhysicalID,
	users streamUsers,
) (*fseStream, error) {
	api, err := loadFSE()
	if err != nil {
		return nil, fmt.Errorf("load FSEvents: %w", err)
	}
	canonical, err := canonicalDarwinPath(path)
	if err != nil {
		return nil, err
	}
	stream := &fseStream{
		api:      api,
		inbox:    newInbox[string, uint32](wake),
		inFlight: sync.WaitGroup{},
		key:      0,
		native:   0,
		real:     canonical,
		identity: identity,
		users:    users,
		pruning:  atomic.Pointer[streamPruning]{},
	}
	stream.publishPruning()
	if startErr := stream.start(); startErr != nil {
		return nil, startErr
	}
	return stream, nil
}

// start builds the native stream from its single physical root, without retaining Go memory.
func (s *fseStream) start() error {
	api := s.api
	str := api.cfString(0, s.real, cfUTF8)
	if str == 0 {
		return fmt.Errorf("FSEvents could not encode %s", s.real)
	}
	defer api.cfRelease(str)
	paths := api.cfArray(0, &str, 1, api.arrayCallbacks)
	if paths == 0 {
		return errors.New("FSEvents could not allocate path array")
	}
	defer api.cfRelease(paths)
	ctx := api.alloc(unsafe.Sizeof(streamContext{}))
	if ctx == nil {
		return errors.New("FSEvents could not allocate stream context")
	}
	defer api.free(ctx)
	if err := api.attach(s); err != nil {
		return err
	}
	*ctx = streamContext{
		version:   0,
		info:      s.key,
		callbacks: [3]uintptr{},
	}
	s.native = api.create(
		0,
		api.callback,
		ctx,
		paths,
		eventNow,
		streamDelay,
		createNoDefer|createWatchRoot|createFileEvents,
	)
	if s.native == 0 {
		api.detach(s.key)
		return errors.New("FSEventStreamCreate failed")
	}
	api.setQueue(s.native, api.queue)
	if !api.start(s.native) {
		s.stop(false)
		return errors.New("FSEventStreamStart failed")
	}
	return nil
}

// publishPruning copies active predicates before exposing them to a callback.
func (s *fseStream) publishPruning() {
	policies := make([]func(string) bool, 0, len(s.users))
	for _, skip := range s.users {
		if skip == nil {
			s.pruning.Store(nil)
			return
		}
		policies = append(policies, skip)
	}
	s.pruning.Store(&streamPruning{policies: policies})
}

// copyEvents checks pathless flags before reading the native path array and copies strings before returning.
func (s *fseStream) copyEvents(count uintptr, paths, flags unsafe.Pointer) {
	if count == 0 {
		return
	}
	if flags == nil {
		s.inbox.push("", 0, errFSEPayload)
		return
	}
	//nolint:gosec // FSEvents provides a live count-element uint32 flag array for the callback.
	events := unsafe.Slice((*uint32)(flags), count)
	for _, flags := range events {
		if flags&eventLoss != 0 {
			s.inbox.push("", 0, fmt.Errorf(lossFlagsFormat, flags))
			return
		}
	}
	if paths == nil {
		s.inbox.push("", 0, errFSEPayload)
		return
	}
	pruning := s.pruning.Load()
	//nolint:gosec // Paths are count native C strings when UseCFTypes is not requested.
	for i, path := range unsafe.Slice((**byte)(paths), count) {
		if path == nil {
			s.inbox.push("", 0, errFSEPayload)
			return
		}
		name := unix.BytePtrToString(path)
		if rel, ok := relativeChild(s.real, name); ok && pruning.skips(rel) {
			continue
		}
		s.inbox.push(name, events[i], nil)
	}
}

// stop detaches the key first and joins admitted callbacks before releasing native state.
func (s *fseStream) stop(started bool) {
	s.api.detach(s.key)
	if started {
		s.api.stop(s.native)
	}
	s.api.invalidate(s.native)
	s.inFlight.Wait()
	s.api.release(s.native)
}

// mapPath translates native root spelling and preserves the spelling of descendant entries.
func (s *fseStream) mapPath(root, path string) (string, bool) {
	if !under(s.real, path) {
		return "", false
	}
	return filepath.Join(root, path[len(s.real):]), true
}

// canonicalDarwinPath gets the spelling of the open path from the filesystem, including case and /private aliases.
func canonicalDarwinPath(path string) (_ string, result error) {
	fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer func() { result = errors.Join(result, unix.Close(fd)) }()
	var buffer [unix.PathMax]byte
	// x/sys has no Darwin F_GETPATH buffer wrapper. Retain the audited call on both supported architectures.
	//nolint:gosec,staticcheck // F_GETPATH writes into the live PATH_MAX buffer only during this call.
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), unix.F_GETPATH, uintptr(unsafe.Pointer(&buffer[0])))
	if errno != 0 {
		return "", errno
	}
	return unix.ByteSliceToString(buffer[:]), nil
}
