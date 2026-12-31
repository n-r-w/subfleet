package chattitle

import (
	"sync"

	"github.com/samber/mo"

	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
)

// Diagnostics tracks the most recent background chat title generation failure in memory.
type Diagnostics struct {
	mu          sync.Mutex                         // Guards lastFailure across worker, settings, and status reads.
	lastFailure mo.Option[domainchattitle.Failure] // Most recent unrecovered failure, cleared on success or edit.
}

// NewDiagnostics creates an empty in-memory diagnostics holder.
func NewDiagnostics() *Diagnostics {
	return &Diagnostics{
		mu:          sync.Mutex{},
		lastFailure: mo.None[domainchattitle.Failure](),
	}
}

// Record stores the most recent chat title generation failure.
func (d *Diagnostics) Record(failure domainchattitle.Failure) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastFailure = mo.Some(failure)
}

// Clear removes any stored chat title generation failure.
func (d *Diagnostics) Clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastFailure = mo.None[domainchattitle.Failure]()
}

// Get returns the most recent chat title generation failure when present.
func (d *Diagnostics) Get() mo.Option[domainchattitle.Failure] {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastFailure
}
