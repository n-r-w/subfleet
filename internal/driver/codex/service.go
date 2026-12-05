// Package codex owns the Codex app-server protocol and subprocess.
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
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// handler names the stdio app-server compatibility route.
const handler = "app-server-rpc"

// Service prepares, launches and continues Codex conversations.
type Service struct{}

var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ session.Driver                = (*Service)(nil)
)

// New constructs the Codex adapter.
func New() *Service { return &Service{} }

// CheckAvailability identifies the local CLI and selects its app-server handler.
func (*Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	env, err := launchEnv(backend)
	if err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	backend.Env = env
	return common.ProbeVersion(ctx, backend, compatibility())
}

// compatibility gives the minimum and verified CLI releases for this protocol.
func compatibility() common.Compatibility {
	return common.Compatibility{
		HandlerID: handler,
		Minimum:   "0.136.0",
		Verified:  []string{"0.172.0"},
		Prefixes:  []string{"codex-cli", "codex"},
	}
}

// launchEnv applies the configured Codex home to both the probe and the app-server.
func launchEnv(backend config.Backend) (map[string]string, error) {
	const nativeHome = "CODEX_HOME"
	var options backendSettings
	if err := json.Unmarshal(backend.Settings, &options); err != nil {
		return nil, fmt.Errorf("read Codex backend options: %w", err)
	}
	if options.Home == "" {
		return backend.Env, nil
	}
	env := make(map[string]string, len(backend.Env)+1)
	maps.Copy(env, backend.Env)
	env[nativeHome] = options.Home
	return env, nil
}
