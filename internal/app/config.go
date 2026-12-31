package app

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/domain/client"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	antigravityconfig "github.com/n-r-w/subfleet/internal/infra/antigravity/config"
	claudeconfig "github.com/n-r-w/subfleet/internal/infra/claude/config"
	codexconfig "github.com/n-r-w/subfleet/internal/infra/codex/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	acpantigravity "github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	acpgeneric "github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	piconfig "github.com/n-r-w/subfleet/internal/infra/pi/config"
)

// OrchestratorClientDecoders returns the registered orchestrator client configuration decoders.
func OrchestratorClientDecoders() map[string]config.OrchestratorClientConfigDecoder {
	return map[string]config.OrchestratorClientConfigDecoder{
		client.Antigravity: antigravityconfig.NewConfigDecoder(),
		client.Claude:      claudeconfig.NewConfigDecoder(),
		client.Codex:       codexconfig.NewConfigDecoder(),
		client.Pi:          piconfig.NewConfigDecoder(),
	}
}

// LoadConfig loads startup YAML with the daemon's registered driver decoders.
func LoadConfig(path string) (policy.Config, error) {
	cfg, err := config.Load(path, map[driver.Kind]config.DriverConfigDecoder{
		driver.PiRPC:          pi.NewConfigDecoder(),
		driver.CodexAppServer: codex.NewConfigDecoder(),
		driver.ACP:            acp.NewConfigDecoder(acpProfiles("")),
	}, OrchestratorClientDecoders())
	if err != nil {
		return policy.Config{}, fmt.Errorf("load daemon configuration: %w", err)
	}
	return cfg, nil
}

// acpProfiles returns the shared ACP profile registrations wired into config and runtime.
func acpProfiles(antigravityLogsDir string) map[driver.ProfileKind]acp.ProfileRegistration {
	return map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic:     acpgeneric.Registration(),
		driver.Antigravity: acpantigravity.Registration(antigravityLogsDir),
	}
}
