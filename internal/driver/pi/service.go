// Package pi implements Pi's version detection and RPC stdio protocol.
package pi

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// Service prepares and launches configured Pi installations.
type Service struct{}

// Service supplies Pi prerequisite checks to the catalog.
var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ session.Driver                = (*Service)(nil)
)

// New constructs the Pi adapter.
func New() *Service { return &Service{} }

// CheckAvailability identifies the local Pi CLI and selects its RPC handler.
func (*Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	return common.ProbeVersion(ctx, backend, compatibility())
}

// compatibility selects the Pi RPC handler for version discovery and launch.
func compatibility() common.Compatibility {
	const handler = "agent-settled-rpc"
	const verified = "1.7.0"
	return common.Compatibility{
		HandlerID: handler,
		Minimum:   "",
		Verified:  []string{verified},
		Prefixes:  nil,
	}
}
