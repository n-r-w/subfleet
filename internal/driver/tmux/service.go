// Package tmux implements terminal-backed executable prerequisites.
package tmux

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
)

// Service checks availability of configured terminal installations.
type Service struct{}

// Service supplies terminal backend prerequisite checks to the catalog.
var _ discovery.AvailabilityChecker = (*Service)(nil)

// New constructs the tmux adapter.
func New() *Service { return &Service{} }

// CheckAvailability locates tmux without opening a socket and probes the profile CLI.
func (*Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	const executable = "tmux"
	if backend.Profile != driver.Antigravity {
		return catalog.Availability{
			Failure:   fmt.Errorf("unknown terminal profile %q", backend.Profile),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	if _, err := common.LookPath(executable, backend.Env); err != nil {
		return catalog.Availability{Failure: err, Version: "", HandlerID: "", Warning: ""}
	}
	return common.ProbeVersion(ctx, backend, antigravity.Compatibility())
}
