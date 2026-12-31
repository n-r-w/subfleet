//go:build !integration

package acp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// TestThinkingCacheProbeTTLAndKeyIsolation verifies probe hit/miss TTL caching and key isolation
// across profile, executable, environment, and model list changes.
func TestThinkingCacheProbeTTLAndKeyIsolation(t *testing.T) {
	t.Parallel()

	// Arrange a deterministic clock and mock ModelThinkingProfile.
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache := newThinkingCache(func() time.Time { return now })
	ctrl := gomock.NewController(t)
	provider := NewMockModelThinkingProfile(ctrl)

	snapshot := LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      "/usr/local/bin/agy",
		ExtraArgs:       nil,
		Env:             map[string]string{"ACCOUNT": "a"},
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	models := []string{"gemini-4-neon", "gemini-4-carbon"}
	expected := map[string][]string{
		"gemini-4-neon":   {"low", "medium", "high"},
		"gemini-4-carbon": {"low", "high"},
	}

	// Act & Assert: repeated probe within hit TTL calls provider once and returns clones.
	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), snapshot.Executable, snapshot.Env, models).
		Return(expected).
		Times(1)
	first := cache.probe(t.Context(), snapshot, models, provider)
	require.Equal(t, expected, first)
	first["gemini-4-neon"][0] = "mutated"
	second := cache.probe(t.Context(), snapshot, models, provider)
	require.Equal(t, expected, second)

	// Act & Assert: advancing past thinkingProbeCacheTTL refreshes the cached result.
	now = now.Add(thinkingProbeCacheTTL)
	refreshed := map[string][]string{"gemini-4-neon": {"low", "high", "xhigh"}}
	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), snapshot.Executable, snapshot.Env, models).
		Return(refreshed).
		Times(1)
	require.Equal(t, refreshed, cache.probe(t.Context(), snapshot, models, provider))

	// Act & Assert: empty probe result is cached for thinkingProbeMissTTL and retried afterwards.
	otherEnv := snapshot
	otherEnv.Env = map[string]string{"ACCOUNT": "b"}
	provider.EXPECT().ModelThinkingLevels(gomock.Any(), otherEnv.Executable, otherEnv.Env, models).Return(nil).Times(1)
	require.Nil(t, cache.probe(t.Context(), otherEnv, models, provider))
	require.Nil(t, cache.probe(t.Context(), otherEnv, models, provider))

	now = now.Add(thinkingProbeMissTTL)
	recovered := map[string][]string{"gemini-4-neon": {"medium"}}
	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), otherEnv.Executable, otherEnv.Env, models).
		Return(recovered).
		Times(1)
	require.Equal(t, recovered, cache.probe(t.Context(), otherEnv, models, provider))

	// Act & Assert: changing profile or model list isolates the cache key.
	otherProfile := snapshot
	otherProfile.Profile = driver.Generic
	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), otherProfile.Executable, otherProfile.Env, models).
		Return(expected).
		Times(1)
	require.Equal(t, expected, cache.probe(t.Context(), otherProfile, models, provider))

	subset := []string{"gemini-4-neon"}
	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), snapshot.Executable, snapshot.Env, subset).
		Return(recovered).
		Times(1)
	require.Equal(t, recovered, cache.probe(t.Context(), snapshot, subset, provider))
}

// TestThinkingCacheInvalidateBackend verifies that invalidating one backend clears both observed and probed entries
// without disturbing entries keyed by other executables, profiles, or environments.
func TestThinkingCacheInvalidateBackend(t *testing.T) {
	t.Parallel()

	// Arrange a cache populated with observed and probed entries for two distinct backends and an env-superset backend.
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cache := newThinkingCache(func() time.Time { return now })
	ctrl := gomock.NewController(t)
	provider := NewMockModelThinkingProfile(ctrl)

	target := LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      "/usr/local/bin/agy",
		ExtraArgs:       nil,
		Env:             map[string]string{"A": "1"},
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	supersetEnv := target
	supersetEnv.Env = map[string]string{"A": "1", "B": "2"}
	otherBin := target
	otherBin.Executable = "/opt/agy"

	models := []string{"gemini-4-neon"}
	initial := map[string][]string{"gemini-4-neon": {"low", "high"}}
	refreshed := map[string][]string{"gemini-4-neon": {"low", "high", "xhigh"}}

	cache.recordObserved(target, "gemini-4-neon", []string{"low"})
	cache.recordObserved(supersetEnv, "gemini-4-neon", []string{"medium"})
	cache.recordObserved(otherBin, "gemini-4-neon", []string{"high"})

	provider.EXPECT().ModelThinkingLevels(gomock.Any(), target.Executable, target.Env, models).Return(initial).Times(1)
	provider.EXPECT().ModelThinkingLevels(gomock.Any(), supersetEnv.Executable, supersetEnv.Env, models).
		Return(initial).Times(1)
	provider.EXPECT().ModelThinkingLevels(gomock.Any(), otherBin.Executable, otherBin.Env, models).
		Return(initial).Times(1)
	require.Equal(t, initial, cache.probe(t.Context(), target, models, provider))
	require.Equal(t, initial, cache.probe(t.Context(), supersetEnv, models, provider))
	require.Equal(t, initial, cache.probe(t.Context(), otherBin, models, provider))

	// Act by invalidating only the target backend (plus no-op calls on nil cache and empty executable).
	var nilCache *thinkingCache
	nilCache.invalidateBackend(target.Profile, target.Executable, target.Env)
	cache.invalidateBackend(target.Profile, "", target.Env)
	cache.invalidateBackend(target.Profile, target.Executable, target.Env)

	// Assert target observed and probed entries are gone while sibling env and bin entries remain cached.
	require.Nil(t, cache.observedFor(target))
	require.Equal(t, map[string][]string{"gemini-4-neon": {"medium"}}, cache.observedFor(supersetEnv))
	require.Equal(t, map[string][]string{"gemini-4-neon": {"high"}}, cache.observedFor(otherBin))

	provider.EXPECT().
		ModelThinkingLevels(gomock.Any(), target.Executable, target.Env, models).
		Return(refreshed).
		Times(1)
	require.Equal(t, refreshed, cache.probe(t.Context(), target, models, provider))
	require.Equal(t, initial, cache.probe(t.Context(), supersetEnv, models, provider))
	require.Equal(t, initial, cache.probe(t.Context(), otherBin, models, provider))
}

// TestThinkingCacheObservedAndCapabilitiesPrecedence verifies cross-session observation isolation
// and capability precedence: active live options > observed levels > probed levels.
func TestThinkingCacheObservedAndCapabilitiesPrecedence(t *testing.T) {
	t.Parallel()

	// Arrange a shared cache with observed thinking levels scoped by backend identity.
	cache := newThinkingCache(nil)
	snapshot := LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      "/usr/local/bin/agent",
		ExtraArgs:       nil,
		Env:             map[string]string{"WORKSPACE": "one"},
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	otherEnv := snapshot
	otherEnv.Env = map[string]string{"WORKSPACE": "two"}

	cache.recordObserved(snapshot, "model-active", []string{"low"})
	cache.recordObserved(snapshot, "model-observed", []string{"low", "medium"})

	// Assert observed levels are isolated by environment and defensively cloned.
	got := cache.observedFor(snapshot)
	require.Equal(t, map[string][]string{
		"model-active":   {"low"},
		"model-observed": {"low", "medium"},
	}, got)
	got["model-observed"][0] = "mutated"
	require.Equal(t, []string{"low", "medium"}, cache.observedFor(snapshot)["model-observed"])
	require.Nil(t, cache.observedFor(otherEnv))

	// Arrange a protocol instance with live options for model-active and probed fallbacks for others.
	ctrl := gomock.NewController(t)
	profile := NewMockProfile(ctrl)
	agentCaps := handshake.AgentCapabilities{
		Images:             true,
		LoadSession:        false,
		SupportsResume:     false,
		NativeSystemPrompt: false,
		Meta:               nil,
	}
	profile.EXPECT().SupportsSteering(agentCaps).Return(false)

	p := &protocol{
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		handle:              nil,
		snapshot:            snapshot,
		profile:             profile,
		session:             nil,
		timeouts:            defaultTimeouts(),
		clientVersion:       "",
		nextID:              0,
		initialized:         false,
		managedOpened:       false,
		caps:                agentCaps,
		sessionID:           "sess-1",
		commandActive:       false,
		suppressUsage:       false,
		items:               managedItems{},
		options: []handshake.ConfigOption{
			{
				Type:     "select",
				ID:       "model",
				Category: handshake.CategoryModel,
				Options: []handshake.Choice{
					{Value: "model-active", Options: nil},
					{Value: "model-observed", Options: nil},
					{Value: "model-probed", Options: nil},
				},
				CurrentValue: "model-active",
			},
			{
				Type:     "select",
				ID:       "thinking",
				Category: handshake.CategoryThoughtLevel,
				Options: []handshake.Choice{
					{Value: "high", Options: nil},
					{Value: "xhigh", Options: nil},
				},
				CurrentValue: "high",
			},
		},
		thinking: cache,
		modelThinking: map[string][]string{
			"model-active":   {"minimal"},
			"model-observed": {"minimal"},
			"model-probed":   {"low", "high"},
		},
		revision:       1,
		suppressReplay: false,
		coalescer:      updates.NewCoalescer(nil, nil, nil),
		sub:            submission.State{},
		loss:           nil,
		draining:       false,
		drained:        nil,
		retryTimer:     nil,
		pendingRetry:   nil,
	}

	// Act by reading capabilities from the protocol state.
	caps := p.capabilities()

	// Assert live > observed > probed precedence for each advertised model.
	require.Equal(t, []chat.Model{
		{Name: "model-active", Thinking: []string{"high", "xhigh"}, ModelOnly: true},
		{Name: "model-observed", Thinking: []string{"low", "medium"}, ModelOnly: true},
		{Name: "model-probed", Thinking: []string{"low", "high"}, ModelOnly: true},
	}, caps.Models)

	// Assert every selectable model supports images with no published ceilings.
	for _, model := range caps.Models {
		limit := caps.Images[model.Name]
		require.True(t, limit.Supported, model.Name)
		require.True(t, limit.MaxPerMessage.IsNone(), model.Name)
		require.True(t, limit.MaxPerRequest.IsNone(), model.Name)
	}
}
