//go:build !integration

package mcp

import (
	"testing"

	"github.com/samber/mo"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

type testMocks struct {
	calls         *MockCallJournal
	signals       *MockCallSignals
	catalog       *MockCatalog
	orchestrators *MockOrchestrators
	status        *MockStatus
	sessions      *MockSessions
	workflows     *MockWorkflows
	memory        *MockMemory
	service       *Service
}

func newTestMocks(t *testing.T) testMocks {
	t.Helper()
	ctrl := gomock.NewController(t)
	m := testMocks{
		calls:         NewMockCallJournal(ctrl),
		signals:       NewMockCallSignals(ctrl),
		catalog:       NewMockCatalog(ctrl),
		orchestrators: NewMockOrchestrators(ctrl),
		status:        NewMockStatus(ctrl),
		sessions:      NewMockSessions(ctrl),
		workflows:     NewMockWorkflows(ctrl),
		memory:        NewMockMemory(ctrl),
		service:       nil,
	}
	m.service = New(
		m.catalog,
		m.orchestrators,
		m.status,
		m.sessions,
		m.workflows,
		m.calls,
		m.signals,
		m.memory,
	)
	return m
}

func testWorkflowCatalog(enabled bool) config.WorkflowCatalog {
	var workflows map[string]workflow.Definition
	var workflowGrants config.Grants
	if enabled {
		workflows = map[string]workflow.Definition{
			"review": {
				ID:          "review",
				Description: "Review changes",
				Prompt:      mo.None[string](),
				Initial:     "inspect",
				Order:       []string{"inspect"},
				Stages: map[string]workflow.Stage{
					"inspect": {
						ID:          "inspect",
						Description: mo.Some("Inspect code"),
						Goal:        "",
						Prompt:      "Check diffs.",
						Initial:     true,
						Final:       true,
						Outgoing:    nil,
					},
				},
				Transitions: nil,
			},
		}
		workflowGrants = config.Grants{
			All:   true,
			Names: nil,
		}
	}
	return config.WorkflowCatalog{
		Definitions: workflows,
		Orchestrator: config.Permissions{
			Agents: config.Grants{
				All:   true,
				Names: nil,
			},
			Workflows: workflowGrants,
		},
		Agents: map[string]config.Agent{
			"worker": {
				MemoryScope:    memory.ScopeNone,
				MaxWaitSeconds: mo.None[int](),
				Permissions: config.Permissions{
					Agents: config.Grants{
						All:   false,
						Names: nil,
					},
					Workflows: workflowGrants,
				},
				InitialWorkflow:  mo.None[string](),
				Backend:          "",
				Description:      "Worker role",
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

func testStandaloneActor() delegation.Identity {
	return delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		SessionID:           mo.None[string](),
		OrchestratorID:      mo.Some("orch-1"),
		Agent:               config.Orchestrator,
		Depth:               0,
		Origin:              delegation.Origin{},
	}
}

func testDelegatedActor() delegation.Identity {
	return delegation.Identity{
		ManagedRootID:       mo.None[string](),
		RootProjectKey:      "",
		RootProjectExcluded: false,
		SessionID:           mo.Some("sess-1"),
		OrchestratorID:      mo.Some("orch-delegated"),
		Agent:               "worker",
		Depth:               1,
		Origin:              delegation.Origin{},
	}
}
