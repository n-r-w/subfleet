package app

import (
	"fmt"

	"github.com/n-r-w/subfleet/internal/config"
	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	infraantigravity "github.com/n-r-w/subfleet/internal/infra/antigravity"
	antigravityconfig "github.com/n-r-w/subfleet/internal/infra/antigravity/config"
	infracodex "github.com/n-r-w/subfleet/internal/infra/codex"
	codexconfig "github.com/n-r-w/subfleet/internal/infra/codex/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	acpantigravity "github.com/n-r-w/subfleet/internal/infra/driver/acp/antigravity"
	acpgeneric "github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity"
	piconfig "github.com/n-r-w/subfleet/internal/infra/pi/config"
)

// OrchestratorClientDecoders returns the registered orchestrator client configuration decoders.
func OrchestratorClientDecoders() map[string]config.OrchestratorClientConfigDecoder {
	return map[string]config.OrchestratorClientConfigDecoder{
		infraantigravity.ClientName: antigravityconfig.NewConfigDecoder(),
		infracodex.ClientName:       codexconfig.NewConfigDecoder(),
		domainclient.Pi:             piconfig.NewConfigDecoder(),
	}
}

// LoadConfig loads startup YAML with the daemon's registered driver decoders.
func LoadConfig(path string) (policy.Config, error) {
	terminal := tmux.NewConfigDecoder(terminalProfiles(""))
	cfg, err := config.Load(path, map[driver.Kind]config.DriverConfigDecoder{
		driver.PiRPC:          pi.NewConfigDecoder(),
		driver.CodexAppServer: codex.NewConfigDecoder(),
		driver.TmuxSession:    terminal,
		driver.ACP:            acp.NewConfigDecoder(acpProfiles("")),
	}, map[driver.Kind]config.ServerConfigDecoder{driver.TmuxSession: terminal}, OrchestratorClientDecoders())
	if err != nil {
		return policy.Config{}, fmt.Errorf("load daemon configuration: %w", err)
	}
	return cfg, nil
}

// terminalProfiles returns the shared terminal profile registrations wired into config and runtime.
func terminalProfiles(antigravityLogsDir string) map[driver.ProfileKind]tmux.ProfileRegistration {
	return map[driver.ProfileKind]tmux.ProfileRegistration{
		driver.Antigravity: antigravity.Registration(antigravityLogsDir),
	}
}

// acpProfiles returns the shared ACP profile registrations wired into config and runtime.
func acpProfiles(antigravityLogsDir string) map[driver.ProfileKind]acp.ProfileRegistration {
	return map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic:     acpgeneric.Registration(),
		driver.Antigravity: acpantigravity.Registration(antigravityLogsDir),
	}
}
