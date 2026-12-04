package catalog

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=catalog -build_constraint=!integration github.com/n-r-w/subfleet-go/internal/usecase/catalog AvailabilityChecker

// AvailabilityChecker checks an installation using its driver-specific prerequisites.
type AvailabilityChecker interface {
	CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability
}
