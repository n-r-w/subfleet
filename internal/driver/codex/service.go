// Package codex implements Codex app-server prerequisites.
package codex

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
	discovery "github.com/n-r-w/subfleet-go/internal/usecase/catalog"
)

// Service checks availability of configured Codex installations.
type Service struct{}

// Service supplies Codex prerequisite checks to the catalog.
var _ discovery.AvailabilityChecker = (*Service)(nil)

// New constructs the Codex adapter.
func New() *Service { return &Service{} }

// CheckAvailability identifies the local Codex CLI and selects its app-server handler.
func (*Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	const (
		handler       = "app-server-rpc"
		minimum       = "0.136.0"
		verified      = "0.172.0"
		nativeHome    = "CODEX_HOME"
		cliPrefix     = "codex-cli"
		commandPrefix = "codex"
	)
	var options backendSettings
	if err := json.Unmarshal(backend.Settings, &options); err != nil {
		return catalog.Availability{
			Failure:   fmt.Errorf("read Codex backend options: %w", err),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	if options.Home != "" {
		env := make(map[string]string, len(backend.Env)+1)
		maps.Copy(env, backend.Env)
		env[nativeHome] = options.Home
		backend.Env = env
	}
	return common.ProbeVersion(
		ctx,
		backend,
		common.Compatibility{
			HandlerID: handler,
			Minimum:   minimum,
			Verified:  []string{verified},
			Prefixes:  []string{cliPrefix, commandPrefix},
		},
	)
}
