//go:build !integration

package mcp

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestProjectCallerSchemas verifies caller-scoped argument omission and required fields without mutating base schemas.
func TestProjectCallerSchemas(t *testing.T) {
	t.Parallel()

	// Arrange a freshly registered MCP service holding the static base input schemas.
	service := New(nil, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	external := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   false,
		managed:     false,
	}
	managed := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   false,
		managed:     true,
	}
	delegated := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   true,
		managed:     false,
	}

	type schemaExpectation struct {
		tool     string
		shape    callerShape
		wantKeys []string
		wantReq  []string
	}
	cases := []schemaExpectation{
		{
			tool:     toolInit,
			shape:    external,
			wantKeys: []string{"cwd"},
			wantReq:  nil,
		},
		{
			tool:     toolInit,
			shape:    managed,
			wantKeys: nil,
			wantReq:  nil,
		},
		{
			tool:     toolInit,
			shape:    delegated,
			wantKeys: nil,
			wantReq:  nil,
		},
		{
			tool:     toolActivate,
			shape:    external,
			wantKeys: []string{"cwd", "description", "orchestrator_token", "revision", "run_id", "workflow_id"},
			wantReq:  []string{"orchestrator_token", "workflow_id"},
		},
		{
			tool:     toolActivate,
			shape:    managed,
			wantKeys: []string{"description", "orchestrator_token", "revision", "run_id", "workflow_id"},
			wantReq:  []string{"orchestrator_token", "workflow_id"},
		},
		{
			tool:     toolActivate,
			shape:    delegated,
			wantKeys: []string{"description", "revision", "run_id", "workflow_id"},
			wantReq:  []string{"workflow_id"},
		},
		{
			tool:     toolFind,
			shape:    external,
			wantKeys: []string{"cwd", "orchestrator_token"},
			wantReq:  []string{"orchestrator_token"},
		},
		{
			tool:     toolFind,
			shape:    managed,
			wantKeys: []string{"orchestrator_token"},
			wantReq:  []string{"orchestrator_token"},
		},
		{
			tool:     toolFind,
			shape:    delegated,
			wantKeys: nil,
			wantReq:  nil,
		},
		{
			tool:     toolInspect,
			shape:    external,
			wantKeys: []string{"orchestrator_token", "run_id"},
			wantReq:  []string{"orchestrator_token", "run_id"},
		},
		{
			tool:     toolInspect,
			shape:    managed,
			wantKeys: []string{"orchestrator_token", "run_id"},
			wantReq:  []string{"orchestrator_token", "run_id"},
		},
		{
			tool:     toolInspect,
			shape:    delegated,
			wantKeys: []string{"run_id"},
			wantReq:  []string{"run_id"},
		},
		{
			tool:     toolTransition,
			shape:    external,
			wantKeys: []string{"basis", "ground", "orchestrator_token", "revision", "run_id", "to"},
			wantReq:  []string{"orchestrator_token", "run_id", "revision", "to", "basis"},
		},
		{
			tool:     toolTransition,
			shape:    delegated,
			wantKeys: []string{"basis", "ground", "revision", "run_id", "to"},
			wantReq:  []string{"run_id", "revision", "to", "basis"},
		},
		{
			tool:     toolExit,
			shape:    managed,
			wantKeys: []string{"orchestrator_token", "reason", "revision", "run_id"},
			wantReq:  []string{"orchestrator_token", "run_id", "revision", "reason"},
		},
		{
			tool:     toolExit,
			shape:    delegated,
			wantKeys: []string{"reason", "revision", "run_id"},
			wantReq:  []string{"run_id", "revision", "reason"},
		},
		{
			tool:     toolStart,
			shape:    delegated,
			wantKeys: []string{"cwd", "description", "orchestrator_token", "prompt", "subagent"},
			wantReq:  []string{"orchestrator_token", "subagent", "prompt", "cwd", "description"},
		},
	}

	for _, tc := range cases {
		// Act by projecting the registered schema for the selected caller mode.
		base := service.inputs[tc.tool]
		require.NotNil(t, base, "missing schema for %s", tc.tool)
		projected := base.forCaller(tc.tool, tc.shape)

		// Assert the projected properties and required fields match the caller mode.
		require.Equal(
			t,
			tc.wantKeys,
			slices.Sorted(maps.Keys(projected.schema.Properties)),
			"%s %+v",
			tc.tool,
			tc.shape,
		)
		require.Equal(t, tc.wantReq, projected.schema.Required, "%s %+v", tc.tool, tc.shape)
	}

	// Assert projecting never mutates the static base schemas used by SDK validation.
	require.Contains(t, service.inputs[toolInit].schema.Properties, argCWD)
	require.Contains(t, service.inputs[toolActivate].schema.Properties, argOrchestratorToken)
	require.Contains(t, service.inputs[toolActivate].schema.Properties, argCWD)
	require.NotContains(t, service.inputs[toolActivate].schema.Required, argOrchestratorToken)
	require.Nil(t, (*argumentSchema)(nil).forCaller(toolInit, managed))
	require.Nil(t, projectInputSchema(toolInit, nil, managed))
}

// TestCallerProjectedArgumentAdvice checks that argument errors never advertise arguments hidden from the caller.
func TestCallerProjectedArgumentAdvice(t *testing.T) {
	t.Parallel()

	// Arrange the static input schemas registered on the service.
	service := New(nil, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	managed := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   false,
		managed:     true,
	}
	delegated := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   true,
		managed:     false,
	}
	external := callerShape{
		memoryScope: 0,
		subagents:   false,
		delegated:   false,
		managed:     false,
	}

	// Act by formatting invalid-argument advice for hidden and caller-required parameters.
	managedInitAdvice := service.inputs[toolInit].forCaller(toolInit, managed).advice(toolInit, []byte(`{"extra":1}`))
	delegatedFindAdvice := service.inputs[toolFind].forCaller(toolFind, delegated).
		advice(toolFind, []byte(`{"extra":1}`))
	delegatedActivateAdvice := service.inputs[toolActivate].forCaller(toolActivate, delegated).
		advice(toolActivate, []byte(`{"extra":1}`))
	externalInspectAdvice := service.inputs[toolInspect].forCaller(toolInspect, external).
		advice(toolInspect, []byte(`{"run_id":123}`))

	// Act by diagnosing invalid memory arguments without exposing caller values.
	memoryAdvice := service.inputs[toolMemoryRecall].advice(toolMemoryRecall,
		[]byte(`{"block_types":["private-token"],"limit":9999,"query":""}`))

	// Assert corrections describe the registered choices and bounds.
	require.Contains(t, memoryAdvice, `Each item in argument "block_types" must be one of`)
	require.Contains(t, memoryAdvice, `Argument "limit" must be between`)
	require.Contains(t, memoryAdvice, `Argument "query" must not be empty.`)
	require.NotContains(t, memoryAdvice, "private-token")
	require.NotContains(t, memoryAdvice, "9999")

	// Assert advice reports only the arguments exposed to each caller mode.
	require.NotContains(t, managedInitAdvice, argCWD)
	require.NotContains(t, delegatedFindAdvice, argOrchestratorToken)
	require.NotContains(t, delegatedFindAdvice, argCWD)
	require.NotContains(t, delegatedActivateAdvice, argOrchestratorToken)
	require.NotContains(t, delegatedActivateAdvice, argCWD)
	require.Contains(t, delegatedActivateAdvice, "workflow_id")
	require.Contains(t, externalInspectAdvice, argOrchestratorToken)
	require.Contains(t, externalInspectAdvice, "run_id")
}
