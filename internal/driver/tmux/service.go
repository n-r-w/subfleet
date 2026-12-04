// Package tmux owns terminal-backed sessions and their resources.
package tmux

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// Service owns terminal installations and selects their native profiles.
type Service struct {
	logsDir  string
	socket   string
	profiles map[driver.ProfileKind]Profile
}

var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ session.Driver                = (*Service)(nil)
	_ session.RetainedDriver        = (*Service)(nil)
)

const (
	executable = "tmux" // executable is the tmux client used for all terminal operations.
	pathEnv    = "PATH" // pathEnv records the effective executable search path for a launch.
)

// New constructs the adapter without accessing any tmux server.
func New(logsDir string, server []byte, profiles map[driver.ProfileKind]Profile) (*Service, error) {
	options, err := decodeServer(server)
	if err != nil {
		return nil, err
	}
	return &Service{logsDir: logsDir, socket: options.Socket, profiles: profiles}, nil
}

// CheckAvailability locates tmux without opening a socket and probes the profile CLI.
func (s *Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	profile := s.profiles[backend.Profile]
	if profile == nil {
		return catalog.Availability{
			Failure:   fmt.Errorf("unknown terminal profile %q", backend.Profile),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	if _, err := common.LookPath(executable, terminalEnv(backend.Env)); err != nil {
		return catalog.Availability{Failure: err, Version: "", HandlerID: "", Warning: ""}
	}
	return common.ProbeVersion(ctx, backend, profile.Compatibility())
}
