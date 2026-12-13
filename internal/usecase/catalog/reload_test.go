//go:build !integration

package catalog

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestDiscoveryKeepsOneSnapshotAcrossPublication checks that probing an old installation cannot return a new role.
func TestDiscoveryKeepsOneSnapshotAcrossPublication(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an availability check that pauses after receiving the selected installation.
		checker := NewMockAvailabilityChecker(gomock.NewController(t))
		initial, candidate := discoveryConfig("old"), discoveryConfig("new")
		probing, release := make(chan struct{}), make(chan struct{})
		gomock.InOrder(
			checker.EXPECT().CheckAvailability(gomock.Any(), initial.Backends["old"]).DoAndReturn(
				func(context.Context, config.Backend) catalog.Availability {
					close(probing)
					<-release
					return catalog.Availability{}
				},
			),
			checker.EXPECT().CheckAvailability(gomock.Any(), candidate.Backends["new"]).Return(catalog.Availability{}),
		)
		service := New(initial, map[driver.Kind]AvailabilityChecker{driver.PiRPC: checker})
		listed := make(chan []mcp.Subagent, 1)
		failures := make(chan error, 1)

		// Act by publishing during the first discovery call and listing again after its probe completes.
		go func() {
			agents, err := service.ListSubagents(t.Context(), state.Identity{
				Origin:    state.Origin{},
				Agent:     "reader",
				SessionID: mo.None[string](),
				Depth:     0,
			})
			listed <- agents
			failures <- err
		}()
		<-probing
		service.Publish(candidate)
		close(release)
		initialResult := <-listed
		require.NoError(t, <-failures)
		current, err := service.ListSubagents(t.Context(), state.Identity{
			Origin:    state.Origin{},
			Agent:     "reader",
			SessionID: mo.None[string](),
			Depth:     0,
		})

		// Assert each discovery's description belongs to its probed installation.
		require.NoError(t, err)
		require.Equal(t, []mcp.Subagent{{
			Name:        "worker",
			Description: "old",
		}}, initialResult)
		require.Equal(t, []mcp.Subagent{{
			Name:        "worker",
			Description: "new",
		}}, current)
	})
}

// discoveryConfig uses one role and a separately named installation in each policy.
func discoveryConfig(installation string) config.Config {
	return config.Config{
		Port:                 0,
		StateDir:             "",
		MaxDepth:             3,
		IdleTTLSeconds:       100,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
		ManagedAgents:        nil,
		ServerDriverSettings: nil,
		Workflows:            nil,

		Backends: map[string]config.Backend{
			installation: {
				Driver:    driver.PiRPC,
				Profile:   "",
				Bin:       installation,
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
		},
		Agents: map[string]config.Agent{
			"reader": {
				Type: config.Main,
				Agents: config.Grants{
					All:   true,
					Names: nil,
				},
				Workflows:        config.Grants{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "",
				Description:      "",
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
			"worker": {
				Type:             config.Subagent,
				Agents:           config.Grants{},
				Workflows:        config.Grants{},
				InitialWorkflow:  mo.None[string](),
				Backend:          installation,
				Description:      installation,
				Model:            "",
				Thinking:         "",
				Instructions:     "",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
	}
}
