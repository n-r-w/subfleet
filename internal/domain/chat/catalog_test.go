//go:build !integration

package chat

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestResolveDefaultSelection checks remembered-default, static-config, and native-default precedence.
func TestResolveDefaultSelection(t *testing.T) {
	t.Parallel()
	// Arrange a cached catalog with two models and a compatible backend binding.
	binding := BackendBindingKey("codex", "codex_app_server", "", "codex")
	static := Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}
	remembered := Selection{
		Model:    "gpt-5.4-mini",
		Thinking: "medium",
	}
	catalog := CatalogSnapshot{
		Models: []Model{
			{Name: "gpt-5.4", Thinking: []string{"low", "medium", "high"}, ModelOnly: false},
			{Name: "gpt-5.4-mini", Thinking: []string{"low", "medium"}, ModelOnly: false},
		},
		Images:     nil,
		ImageKnown: true,
	}
	state := OrchestratorState{
		Configuration:      "codex",
		BackendBinding:     binding,
		Catalog:            catalog,
		CatalogUpdatedAtMS: mo.Some[int64](1000),
		DefaultSelection:   mo.Some(remembered),
		StaticSelection:    static,
	}

	// Act and assert remembered default wins when binding, static baseline, and catalog match.
	require.Equal(t, mo.Some(remembered), ResolveDefaultSelection(state, binding, static))

	// Act and assert static configuration edit supersedes older remembered default.
	updatedStatic := Selection{
		Model:    "gpt-5.4",
		Thinking: "low",
	}
	require.Equal(t, mo.Some(updatedStatic), ResolveDefaultSelection(state, binding, updatedStatic))

	// Act and assert clearing static configuration falls back to native default.
	require.True(t, ResolveDefaultSelection(state, binding, Selection{}).IsNone())

	// Act and assert backend reassignment invalidates remembered default.
	otherBinding := BackendBindingKey("antigravity", "acp", "antigravity", "agy")
	require.Equal(t, mo.Some(static), ResolveDefaultSelection(state, otherBinding, static))

	// Act and assert unsupported remembered default falls back to static default.
	staleState := state
	staleState.DefaultSelection = mo.Some(Selection{
		Model:    "retired",
		Thinking: "high",
	})
	require.Equal(t, mo.Some(static), ResolveDefaultSelection(staleState, binding, static))

	// Act and assert remembered default applies when no catalog is cached yet.
	coldState := state
	coldState.Catalog = CatalogSnapshot{}
	require.Equal(t, mo.Some(remembered), ResolveDefaultSelection(coldState, binding, static))
}

// TestBackendBindingKeyDistinguishesDelimiters verifies binding keys cannot collide on punctuation.
func TestBackendBindingKeyDistinguishesDelimiters(t *testing.T) {
	t.Parallel()
	// Arrange two distinct backend tuples that would collide under naive pipe concatenation.
	a := BackendBindingKey("a|b", "codex_app_server", "", "codex")
	b := BackendBindingKey("a", "b|codex_app_server", "", "codex")
	// Act and assert the canonical keys differ.
	require.NotEqual(t, a, b)
}

// TestStartingSettingsAndUnavailableSelection verifies Starting settings edits, send/resume gating, and hold clearing.
func TestStartingSettingsAndUnavailableSelection(t *testing.T) {
	t.Parallel()
	// Arrange a Starting chat seeded with a provisional cached catalog.
	var s State
	s.Status = Starting
	s.Epoch = 1
	s.Controls.Capabilities = Capabilities{
		Images: map[string]ImageLimits{
			"vision": {
				Supported:     true,
				MaxPerMessage: mo.Some[int32](2),
				MaxPerRequest: mo.None[int32](),
			},
		},
		SteerImages: false,
		Revision:    0,
		Effective:   mo.None[Selection](),
		Models: []Model{
			{Name: "vision", Thinking: []string{"high"}, ModelOnly: false},
			{Name: "text", Thinking: nil, ModelOnly: true},
		},
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     true,
		ImageKnown:      true,
	}
	s.ConfiguredSelection = mo.Some(Selection{
		Model:    "text",
		Thinking: "",
	})

	// Act and assert idle Starting allows settings edits and omits images for a known cached text-only model.
	require.True(t, s.CanEditSettings())
	require.True(t, s.CanSend())
	require.False(t, s.ImageBudget(false).Supported)

	// Act by selecting the vision model during Starting.
	ok := s.Select(Request{
		Binding:            mo.None[PromptBinding](),
		EditOwner:          "",
		CorrectionID:       "",
		Images:             nil,
		Text:               "",
		Command:            "",
		Workflow:           "",
		RunID:              "",
		CatalogRevision:    "",
		ItemID:             0,
		Revision:           0,
		AttemptID:          0,
		Epoch:              1,
		CapabilityRevision: 0,
		Choice: Selection{
			Model:    "vision",
			Thinking: "high",
		},
	})
	// Assert selection succeeds and exposes the cached model's published image ceiling.
	require.True(t, ok)
	require.Equal(t, int64(1), s.Controls.SettingsRevision)
	budget := s.ImageBudget(false)
	require.True(t, budget.Supported)
	require.Equal(t, mo.Some[int32](2), budget.MaxPerMessage)
	var limitErr ImageLimitError
	require.ErrorAs(t, budget.Check(3), &limitErr)

	// Arrange live readiness where Desired is missing from the live catalog and a prompt is held in Queue.
	s.Status = Ready
	s.Controls.Desired = mo.Some(Selection{
		Model:    "retired",
		Thinking: "high",
	})
	s.Controls.Capabilities.Revision = 1
	s.Controls.Capabilities.Provisional = false
	s.Queue = []Message{{Binding: mo.None[PromptBinding](), Images: nil, ID: 1, Revision: 1, Text: "check"}}
	s.Controls.Paused = true
	s.Controls.Hold = mo.Some(HoldNotice{
		Kind:   HoldSelection,
		Reason: "retired model is unavailable",
		Selection: mo.Some(Selection{
			Model:    "retired",
			Thinking: "high",
		}),
		ItemID: 1,
	})

	// Act and assert unavailable selection blocks Send and Resume while keeping Settings editable.
	require.True(t, s.UnavailableSelection())
	require.False(t, s.CanSend())
	require.False(t, s.CanResume())
	require.True(t, s.CanEditSettings())

	// Act by repairing Desired to a supported model.
	repaired := s.Select(Request{
		Binding:            mo.None[PromptBinding](),
		EditOwner:          "",
		CorrectionID:       "",
		Images:             nil,
		Text:               "",
		Command:            "",
		Workflow:           "",
		RunID:              "",
		CatalogRevision:    "",
		ItemID:             0,
		Revision:           s.Controls.SettingsRevision,
		AttemptID:          0,
		Epoch:              1,
		CapabilityRevision: 1,
		Choice: Selection{
			Model:    "vision",
			Thinking: "high",
		},
	})
	// Assert repair clears HoldSelection without auto-unpausing, enabling explicit Resume.
	require.True(t, repaired)
	require.False(t, s.UnavailableSelection())
	require.True(t, s.Controls.Hold.IsNone())
	require.True(t, s.Controls.Paused)
	require.True(t, s.CanResume())

	// Act by explicitly resuming the paused queue.
	claimed, claimedOK := s.Claim(true)
	// Assert the held item is claimed cleanly.
	require.True(t, claimedOK)
	require.Len(t, claimed, 1)
	require.False(t, s.Controls.Paused)
}

// TestUnavailableSelectionFixedLiveModel checks fixed-model live session rules with no selectable picker.
func TestUnavailableSelectionFixedLiveModel(t *testing.T) {
	t.Parallel()
	// Arrange a Ready chat whose live session confirmed a fixed model with no selectable catalog.
	var s State
	s.Status = Ready
	s.Controls.Capabilities.Revision = 1
	s.Controls.Capabilities.Provisional = false
	s.Controls.Capabilities.Effective = mo.Some(Selection{
		Model:    "fixed-a",
		Thinking: "medium",
	})
	mismatch := Selection{
		Model:    "other-b",
		Thinking: "high",
	}
	confirmed := Selection{
		Model:    "fixed-a",
		Thinking: "",
	}
	s.Controls.Desired = mo.Some(mismatch)

	// Act and assert mismatched Desired is unavailable and rejected by fixed-model helpers.
	require.True(t, s.UnavailableSelection())
	require.False(t, s.CanSend())
	require.False(t, s.Controls.Capabilities.CanApplySaved(mismatch))
	require.False(t, s.Controls.Capabilities.ConfirmsFixed(mismatch))
	require.False(t, s.Controls.Capabilities.ConfirmsSelection(mismatch))

	// Act and assert confirmed Desired on a live fixed-model session is available and dispatchable.
	s.Controls.Desired = mo.Some(confirmed)
	require.False(t, s.UnavailableSelection())
	require.True(t, s.CanSend())
	require.True(t, s.Controls.Capabilities.CanApplySaved(confirmed))
	require.True(t, s.Controls.Capabilities.ConfirmsFixed(confirmed))
	require.True(t, s.Controls.Capabilities.ConfirmsSelection(confirmed))

	// Act and assert a provisional or unrevised empty snapshot never counts as a confirmed fixed-model session.
	provisional := s.Controls.Capabilities
	provisional.Provisional = true
	require.False(t, provisional.CanApplySaved(confirmed))
	require.False(t, provisional.ConfirmsFixed(confirmed))
	require.False(t, provisional.ConfirmsSelection(confirmed))
	unrevised := s.Controls.Capabilities
	unrevised.Revision = 0
	require.False(t, unrevised.CanApplySaved(confirmed))
	require.False(t, unrevised.ConfirmsFixed(confirmed))
	require.False(t, unrevised.ConfirmsSelection(confirmed))
}

// TestCapabilitiesSameInventory verifies model, thinking, and image inventory checks ignore live-only fields.
func TestCapabilitiesSameInventory(t *testing.T) {
	t.Parallel()

	// Arrange a baseline capability snapshot with models, thinking order, and image limits.
	base := Capabilities{
		Images: map[string]ImageLimits{
			"gpt-5.4": {
				Supported:     true,
				MaxPerMessage: mo.Some[int32](4),
				MaxPerRequest: mo.None[int32](),
			},
		},
		SteerImages: false,
		Revision:    1,
		Effective: mo.Some(Selection{
			Model:    "gpt-5.4",
			Thinking: "high",
		}),
		Models: []Model{
			{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false},
			{Name: "gpt-5.4-mini", Thinking: nil, ModelOnly: true},
		},
		Commands:        []Command{{Name: "/help", Source: "native", Kind: Standalone, Description: "help"}},
		CommandsPending: false,
		Steer:           true,
		Compact:         true,
		Provisional:     false,
		ImageKnown:      true,
	}

	// Act and assert non-inventory fields do not affect SameInventory.
	liveDiff := base
	liveDiff.Revision = 9
	liveDiff.Provisional = true
	liveDiff.Steer = false
	liveDiff.Compact = false
	liveDiff.Commands = nil
	liveDiff.Effective = mo.None[Selection]()
	require.True(t, base.SameInventory(liveDiff))

	// Act and assert each inventory dimension difference returns false.
	modelNameDiff := base
	modelNameDiff.Models = []Model{
		{Name: "gpt-5.5", Thinking: []string{"low", "high"}, ModelOnly: false},
		{Name: "gpt-5.4-mini", Thinking: nil, ModelOnly: true},
	}
	require.False(t, base.SameInventory(modelNameDiff))

	thinkingOrderDiff := base
	thinkingOrderDiff.Models = []Model{
		{Name: "gpt-5.4", Thinking: []string{"high", "low"}, ModelOnly: false},
		{Name: "gpt-5.4-mini", Thinking: nil, ModelOnly: true},
	}
	require.False(t, base.SameInventory(thinkingOrderDiff))

	modelOnlyDiff := base
	modelOnlyDiff.Models = []Model{
		{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: true},
		{Name: "gpt-5.4-mini", Thinking: nil, ModelOnly: true},
	}
	require.False(t, base.SameInventory(modelOnlyDiff))

	imageDiff := base
	imageDiff.Images = map[string]ImageLimits{
		"gpt-5.4": {
			Supported:     false,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		},
	}
	require.False(t, base.SameInventory(imageDiff))

	imageKnownDiff := base
	imageKnownDiff.ImageKnown = false
	require.False(t, base.SameInventory(imageKnownDiff))
}
