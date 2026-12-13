//go:build !integration

package catalog

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestDiscoveryRequiresCurrentEligibility checks registration changes and the shared depth bound.
func TestDiscoveryRequiresCurrentEligibility(t *testing.T) {
	t.Parallel()
	// Arrange a wildcard host and one delegatable role.
	cfg := discoveryConfig("fixture")
	svc := New(cfg, nil)
	reg := state.Registration{
		Name:      "reader",
		Delegated: false,
	}
	require.True(t, svc.Admits(reg))
	actor := state.Identity{
		Origin:    state.Origin{},
		Agent:     "reader",
		SessionID: mo.None[string](),
		Depth:     0,
	}
	// Act and assert: a main-only name is never a delegation target.
	_, _, err := svc.SelectLaunch(actor, "reader")
	require.Error(t, err)
	// Act with a misplaced credential in a subagent name.
	token := "sfo_" + strings.Repeat("b", 64)
	_, _, err = svc.SelectLaunch(actor, "worker-"+token)
	// Assert the refusal keeps the ordinary identifier but not the credential.
	require.ErrorContains(t, err, "worker-")
	require.NotContains(t, err.Error(), token)
	// Act at the configured depth limit.
	candidate := discoveryConfig("other")
	candidate.MaxDepth = 0
	svc.Publish(candidate)
	agents, err := svc.ListSubagents(t.Context(), actor)
	// Assert neither discovery nor launch is available.
	require.NoError(t, err)
	require.Empty(t, agents)
	_, _, err = svc.SelectLaunch(actor, "worker")
	require.Error(t, err)
	// Act by removing the requesting identity from an otherwise valid catalog.
	delete(cfg.Agents, "reader")
	svc.Publish(cfg)
	agents, err = svc.ListSubagents(t.Context(), actor)
	// Assert an unbound agent cannot borrow the wildcard.
	require.ErrorContains(t, err, "reader")
	require.Nil(t, agents)
}
