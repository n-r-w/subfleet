// Package pi implements Pi's backend prerequisites.
package pi

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
)

// Service checks availability of configured Pi installations.
type Service struct{}

// Service supplies Pi prerequisite checks to the catalog.
var _ discovery.AvailabilityChecker = (*Service)(nil)

// New constructs the Pi adapter.
func New() *Service { return &Service{} }

// CheckAvailability identifies the local Pi CLI and selects its RPC handler.
func (*Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	const handler = "agent-settled-rpc"
	const verified = "1.7.0"
	return common.ProbeVersion(
		ctx,
		backend,
		common.Compatibility{HandlerID: handler, Minimum: "", Verified: []string{verified}, Prefixes: nil},
	)
}
