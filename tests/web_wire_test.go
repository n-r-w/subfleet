//go:build integration

package tests

import (
	"context"

	"github.com/n-r-w/subfleet/tests/internal/operator"
)

// probeWebWire observes raw HTTP delivery on the case's live daemon listener.
func probeWebWire(ctx context.Context, h *runtimeCase, in operator.Request) (any, error) {
	return operator.ProbeWebWire(ctx, h.daemon.Endpoint(), in)
}
