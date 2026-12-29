package fswatch

import (
	"maps"
	"slices"
	"sync"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// inbox bounds distinct paths from one native source. Native readers hold its mutex only to copy data.
type inbox[K comparable, V ~uint32] struct {
	// mu serializes producers with a batch swap by the topology owner.
	mu sync.Mutex
	// paths combines flags for each pending physical path or native token.
	paths map[K]V
	// loss supersedes path data until the owner consumes the batch.
	loss error
	// wake notifies the topology owner.
	wake chan<- struct{}
}

// newInbox creates a native producer buffer.
func newInbox[K comparable, V ~uint32](wake chan<- struct{}) *inbox[K, V] {
	return &inbox[K, V]{
		mu:    sync.Mutex{},
		paths: nil,
		loss:  nil,
		wake:  wake,
	}
}

// push records event flags or loss without sending on a consumer channel.
func (q *inbox[K, V]) push(path K, flags V, loss error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.loss != nil {
		return
	}
	if loss != nil {
		q.loss, q.paths = loss, nil
	} else if _, exists := q.paths[path]; !exists && len(q.paths) == pathLimit {
		q.loss, q.paths = errPressure, nil
	} else {
		if q.paths == nil {
			q.paths = make(map[K]V)
		}
		q.paths[path] |= flags
	}
	poke(q.wake)
}

// take transfers a bounded batch to the topology owner.
func (q *inbox[K, V]) take() (map[K]V, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	paths, loss := q.paths, q.loss
	q.paths, q.loss = nil, nil
	return paths, loss
}

// delivery coalesces a target's loss, latest coverage state, and physical hints independently.
type delivery struct {
	// loss is an out-of-band signal independent of path capacity.
	loss liveworkspace.WatchSignal
	// coverage is the latest Ready or Unavailable result.
	coverage liveworkspace.WatchSignal
	// paths holds the pending changed paths.
	paths map[string]struct{}
}

// put records loss or a more recent registration result.
func (q *delivery) put(signal liveworkspace.WatchSignal) {
	if signal.Kind == liveworkspace.WatchLoss {
		if q.loss.Kind == 0 {
			q.loss = signal
		}
	} else {
		q.coverage = signal
	}
}

// add records a distinct changed path, or collapses a saturated batch to loss.
func (q *delivery) add(path string) bool {
	if _, present := q.paths[path]; !present && len(q.paths) == pathLimit {
		q.paths = nil
		return false
	}
	if q.paths == nil {
		q.paths = make(map[string]struct{})
	}
	q.paths[path] = struct{}{}
	return true
}

// next returns loss first, then coverage, then accumulated paths.
func (q *delivery) next(target liveworkspace.WatchTarget) (liveworkspace.WatchSignal, bool) {
	if q.loss.Kind != 0 {
		return q.loss, true
	}
	if q.coverage.Kind != 0 {
		return q.coverage, true
	}
	if len(q.paths) == 0 {
		return liveworkspace.WatchSignal{}, false
	}
	return liveworkspace.WatchSignal{
		ID:         target.ID,
		Generation: target.Generation,
		Kind:       liveworkspace.WatchChanged,
		Paths:      slices.Collect(maps.Keys(q.paths)),
		Unresolved: "",
		Err:        nil,
	}, true
}

// sent acknowledges only the item accepted by the consumer.
func (q *delivery) sent(kind liveworkspace.WatchSignalKind) {
	switch kind {
	case liveworkspace.WatchLoss:
		q.loss = liveworkspace.WatchSignal{}
	case liveworkspace.WatchChanged:
		q.paths = nil
	case liveworkspace.WatchReady, liveworkspace.WatchUnavailable:
		q.coverage = liveworkspace.WatchSignal{}
	}
}
