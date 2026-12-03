package catalog

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

// AvailabilityChecker checks an installation using its driver-specific prerequisites.
type AvailabilityChecker interface {
	CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability
}
