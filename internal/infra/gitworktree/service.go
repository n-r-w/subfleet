// Package gitworktree inspects and manages local Git checkouts.
package gitworktree

import (
	"time"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
	workspace "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Service provides Git and setup-script operations for local workspaces.
type Service struct {
	files *hostfile.Service
	// setupTimeout bounds the lifetime of a setup script.
	setupTimeout time.Duration
}

// Service implements the workspace and monitoring Git ports.
var (
	_ checkout.GitInspector        = (*Service)(nil)
	_ execution.CheckoutInspector  = (*Service)(nil)
	_ workspace.GitAdapter         = (*Service)(nil)
	_ webmonitor.CheckoutInspector = (*Service)(nil)
	_ workbench.RootCheckoutReader = (*Service)(nil)
)

// New creates the adapter with the shared host-file policy and a setup timeout override.
// A non-positive timeout selects the production default.
func New(files *hostfile.Service, setupTimeout time.Duration) *Service {
	if setupTimeout <= 0 {
		setupTimeout = defaultSetupTimeout
	}
	return &Service{
		files:        files,
		setupTimeout: setupTimeout,
	}
}
