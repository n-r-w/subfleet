package liveworkspace

import (
	"maps"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// feed is the bounded queue and coverage owner for one stream, protected by Service.mu.
type feed struct {
	service *Service
	// id is the opaque connection selector.
	id string
	// wake coalesces notifications without waiting on the SSE writer.
	wake chan struct{}
	// ready reports whether monitor_ready still needs delivery.
	ready bool
	// closed fences further delivery and resolution.
	closed bool
	// revision and visible describe the latest accepted replacement.
	revision int64
	visible  bool
	// requested retains the last accepted body for exact idempotency.
	requested []web.MonitorInterest
	// interests tracks current key state independently of replay.
	interests map[string]*interestState
	// hidden expires physical coverage for an already active hidden page.
	hidden Timer
	// hiddenAt fences callbacks left behind by a previous visibility transition.
	hiddenAt int64
	// cancel stops resolution for an obsolete replacement.
	cancel func()
	// removed coalesces committed removals by owner identity until delivery.
	removed map[web.MonitorRemoved]struct{}
}

var _ webmonitor.MonitorFeed = (*feed)(nil)

// Wake returns the channel used for nonblocking stream notification.
func (f *feed) Wake() <-chan struct{} { return f.wake }

// TryNext consumes one cursor-free event, preferring ready and committed removals.
func (f *feed) TryNext() (web.StreamEvent, bool) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	if f.closed {
		return web.StreamEvent{}, false
	}
	if f.ready {
		f.ready = false
		return monitorEvent(web.StreamEventMonitorReady, web.MonitorEvent{
			ConnectionID: f.id,
			Revision:     0,
			Items:        nil,
			Removed:      nil,
		}), true
	}
	if len(f.removed) != 0 {
		removed := slices.Collect(maps.Keys(f.removed))
		clear(f.removed)
		return monitorEvent(web.StreamEventMonitorRemoved, web.MonitorEvent{
			ConnectionID: "",
			Revision:     0,
			Items:        nil,
			Removed:      removed,
		}), true
	}
	var items []web.MonitorItem
	for _, key := range slices.Sorted(maps.Keys(f.interests)) {
		state := f.interests[key]
		if state.pending {
			if warning, ok := state.warning.Get(); ok && state.item.State == web.MonitorReady {
				items = append(items, warning)
				state.warning = mo.None[web.MonitorItem]()
				f.notify()
				continue
			}
			items = append(items, state.item)
			state.pending, state.item.Dirty = false, false
			state.warning = mo.None[web.MonitorItem]()
		}
	}
	if len(items) == 0 {
		return web.StreamEvent{}, false
	}
	return monitorEvent(web.StreamEventMonitorUpdate, web.MonitorEvent{
		ConnectionID: "",
		Revision:     f.revision,
		Items:        items,
		Removed:      nil,
	}), true
}

// Close immediately invalidates the connection ID and submits native releases.
func (f *feed) Close() {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	f.closeLocked()
}

// closeLocked detaches demand and cancels outstanding resolution and timers.
func (f *feed) closeLocked() {
	if f.closed {
		return
	}
	f.closed = true
	delete(f.service.feeds, f.id)
	if f.hidden != nil {
		f.hidden.Stop()
	}
	if f.cancel != nil {
		f.cancel()
	}
	for _, state := range f.interests {
		f.service.release(state)
	}
	clear(f.interests)
	close(f.wake)
}

// notify wakes a stream without waiting for the transport.
func (f *feed) notify() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// monitorEvent creates a stream event that carries no transcript or cursor state.
func monitorEvent(kind web.StreamEventKind, payload web.MonitorEvent) web.StreamEvent {
	return web.StreamEvent{
		Kind:              kind,
		Monitor:           mo.Some(payload),
		Activity:          mo.None[web.TaskActivity](),
		DeletedTaskIDs:    nil,
		Sync:              mo.None[web.StreamSync](),
		WorkspaceRev:      mo.None[int64](),
		QuotaRev:          mo.None[int64](),
		Session:           mo.None[web.SessionDetail](),
		MissingSessionID:  "",
		TranscriptPatches: mo.None[web.TranscriptPatchesEvent](),
	}
}
