//go:build !integration

package promptsuggestion

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// TestSuggestionPreferences checks opt-in defaults and prompt-only project customization.
func TestSuggestionPreferences(t *testing.T) {
	t.Parallel()
	// Arrange distinct global preferences and a project prompt.
	spec := NamespaceSpec()
	global := map[string]settings.Value{
		"enabled": settings.BoolValue(true), "backend": settings.StringValue("writer"),
		"model": settings.StringValue("fast"), "thinking": settings.StringValue("low"),
		"prompt": settings.StringValue("Global"),
	}
	project := map[string]settings.Value{"prompt": settings.StringValue("Local")}

	// Act on fresh and configured namespaces.
	defaults := DecodeSettings(settings.ResolveNamespace(spec, settings.ScopeGlobal, mo.None[string](), nil, nil))
	effective := DecodeSettings(
		settings.ResolveNamespace(spec, settings.ScopeProject, mo.Some("project"), global, project),
	)

	// Assert generation is opt-in and only the system prompt can differ by project.
	require.False(t, defaults.Enabled)
	require.NotEmpty(t, defaults.Prompt)
	require.Equal(
		t,
		Settings{
			Enabled:  true,
			Backend:  "writer",
			Model:    "fast",
			Thinking: "low",
			Prompt:   "Local",
		},
		effective,
	)
	require.Len(t, settings.ValidatePatch(spec, settings.ScopeProject, settings.Patch{
		Values: global,
		Reset:  nil,
	}), 4)
	project["prompt"] = settings.StringValue("")
	require.NotEmpty(
		t,
		settings.ValidatePatch(spec, settings.ScopeProject, settings.Patch{
			Values: project,
			Reset:  nil,
		}),
	)
}
