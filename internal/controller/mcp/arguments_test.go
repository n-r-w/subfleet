//go:build !integration

package mcp

import (
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/memory"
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

	// Arrange the visible recall selectors for each memory grant.
	recall := service.inputs[toolMemoryRecall]
	recallKeys := []string{
		"block_types",
		"exclude_current",
		"limit",
		"query",
		"scope",
		"since",
		"subagent",
		"target_id",
		"until",
	}
	for _, tc := range []struct {
		scope   memory.Scope
		keys    []string
		choices []any
	}{
		{scope: memory.ScopeAll, keys: recallKeys, choices: []any{"current", "workspace", "all"}},
		{scope: memory.ScopeWorkspace, keys: recallKeys, choices: []any{"current", "workspace"}},
		{
			scope:   memory.ScopeCurrent,
			keys:    []string{"block_types", "limit", "query", "since", "subagent", "target_id", "until"},
			choices: nil,
		},
	} {
		// Act by projecting recall independently of the connection transport.
		shape := callerShape{
			memoryScope: tc.scope,
			subagents:   false,
			delegated:   true,
			managed:     false,
		}
		props := recall.forCaller(toolMemoryRecall, shape).schema.Properties
		// Assert the visible selectors, allowed scope choices, and optional defaults.
		require.Equal(t, tc.keys, slices.Sorted(maps.Keys(props)))
		require.Equal(t, "string", props["target_id"].Type)
		require.InDelta(t, 1, *props["limit"].Minimum, 0)
		require.InDelta(t, 10, *props["limit"].Maximum, 0)
		require.JSONEq(t, "5", string(props["limit"].Default))
		if tc.choices != nil {
			require.Equal(t, tc.choices, props["scope"].Enum)
			require.Equal(t, "boolean", props["exclude_current"].Type)
			require.JSONEq(t, "false", string(props["exclude_current"].Default))
		}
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

// TestMemoryOptionalSchemasNormalizeNullUnions verifies optional pointer schemas expose a single non-null type
// so argument diagnostics report exact field types.
func TestMemoryOptionalSchemasNormalizeNullUnions(t *testing.T) {
	t.Parallel()

	// Arrange the registered memory tool schemas.
	service := New(nil, "test")
	t.Cleanup(func() { require.NoError(t, service.CloseSessions()) })

	// Assert optional pointer fields declare a single non-null type with no nullable union.
	for _, tool := range []string{toolMemoryRecall, toolMemoryGet, toolMemoryScan, toolMemorySessions, toolMemorySketch} {
		for name, prop := range service.inputs[tool].schema.Properties {
			require.NotEmpty(t, prop.Type, "%s.%s should have a single type", tool, name)
			require.Empty(t, prop.Types, "%s.%s should not keep nullable union types", tool, name)
		}
	}

	// Arrange fractional, wrong-typed, and null optional selectors.
	for _, tc := range []struct {
		tool, input, argument, expectedType, actualType string
	}{
		{tool: toolMemoryGet, input: `{"tail":1.5}`, argument: "tail", expectedType: "integer", actualType: "number"},
		{tool: toolMemoryGet, input: `{"to":"bad"}`, argument: "to", expectedType: "integer", actualType: "string"},
		{tool: toolMemoryGet, input: `{"from":0.5}`, argument: "from", expectedType: "integer", actualType: "number"},
		{tool: toolMemoryGet, input: `{"from":null,"tail":1}`, argument: "from", expectedType: "integer", actualType: "null"},
		{
			tool:         toolMemoryRecall,
			input:        `{"query":"x","subagent":null}`,
			argument:     "subagent",
			expectedType: "string",
			actualType:   "null",
		},
	} {
		// Act by diagnosing the supplied arguments.
		advice := service.inputs[tc.tool].advice(tc.tool, []byte(tc.input))
		// Assert each diagnostic names the offending argument and both types.
		require.Contains(t, advice, strconv.Quote(tc.argument))
		require.Contains(t, advice, tc.expectedType)
		require.Contains(t, advice, tc.actualType)
	}
}

// TestMemoryDateValidation verifies strict RFC 3339 shape and timezone offset checks alongside date-only parsing.
func TestMemoryDateValidation(t *testing.T) {
	t.Parallel()

	// Arrange malformed timestamps, a valid fractional offset timestamp, and a date-only bound.
	invalid := []string{
		"2026-12-25T01:02:03+24:00",
		"2026-12-25T01:02:03+01:60",
		"2026-12-25T1:00:00Z",
		"2026-12-25T01:00:00,2Z",
		"2026-02-29T00:00:00Z",
		"2026-02-29",
	}

	for _, raw := range invalid {
		// Act by parsing each invalid date string.
		_, err := memoryDate(&raw, false)

		// Assert the invalid-date query error is returned.
		var queryErr memory.QueryError
		require.ErrorIs(t, err, memory.ErrInvalidQuery, raw)
		require.ErrorAs(t, err, &queryErr, raw)
		require.Equal(t, invalidDateHint, queryErr.Hint, raw)
	}

	// Act by parsing valid uppercase and lowercase RFC 3339 timestamps.
	validCases := []struct {
		raw  string
		want string
	}{
		{raw: "2026-12-25T01:02:03.123456789+04:30", want: "2026-12-25T01:02:03.123456789+04:30"},
		{raw: "2026-12-25t01:02:03z", want: "2026-12-25T01:02:03Z"},
		{raw: "2026-12-25t01:02:03.123+04:30", want: "2026-12-25T01:02:03.123+04:30"},
	}
	for _, tc := range validCases {
		got, err := memoryDate(&tc.raw, false)
		// Assert each instant parses without error and equals its uppercase equivalent.
		require.NoError(t, err, tc.raw)
		require.True(t, got.IsSome(), tc.raw)
		expected, parseErr := time.Parse(time.RFC3339Nano, tc.want)
		require.NoError(t, parseErr, tc.raw)
		require.True(t, got.MustGet().Equal(expected), tc.raw)
	}

	// Act by parsing a date-only lower and upper bound.
	dateOnly := "2026-12-25"
	lower, err := memoryDate(&dateOnly, false)
	require.NoError(t, err)
	upper, err := memoryDate(&dateOnly, true)
	require.NoError(t, err)
	// Assert the day expands to 00:00:00Z through 23:59:59.999999999Z.
	require.Equal(t, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), lower.MustGet())
	require.Equal(t, time.Date(2026, 12, 25, 23, 59, 59, 999_999_999, time.UTC), upper.MustGet())
}
