//go:build !integration

package quota

import (
	"strconv"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// TestQuotaSettingsSpec verifies that changing quota preferences is a global operation.
func TestQuotaSettingsSpec(t *testing.T) {
	t.Parallel()
	// Arrange the quota namespace and overrides for both preferences.
	spec := SettingsNamespaceSpec()
	patch := settings.Patch{
		Values: map[string]settings.Value{
			fieldDisplayMode:           settings.StringValue(string(DisplayModeUsed)),
			fieldDisabledSubscriptions: settings.StringListValue([]string{"one"}),
		},
		Reset: nil,
	}

	// Act by resolving defaults, decoding non-default values, and trying a project override.
	defaults := settings.ResolveNamespace(spec, settings.ScopeGlobal, mo.None[string](), nil, nil)
	defaultPrefs := DecodePreferences(defaults)
	configured := settings.ResolveNamespace(spec, settings.ScopeGlobal, mo.None[string](), patch.Values, nil)
	configuredPrefs := DecodePreferences(configured)
	projectErrors := settings.ValidatePatch(spec, settings.ScopeProject, patch)

	// Assert decoded defaults and overrides, and that neither field accepts project overrides.
	require.Equal(t, settings.Namespace("quota"), spec.Namespace)
	require.Equal(t, DisplayModeRemaining, defaultPrefs.DisplayMode)
	require.Equal(t, []string{}, defaultPrefs.DisabledSubscriptions)
	require.Equal(t, DisplayModeUsed, configuredPrefs.DisplayMode)
	require.Equal(t, []string{"one"}, configuredPrefs.DisabledSubscriptions)
	require.Len(t, projectErrors, 2)
}

// TestValidateQuotaSettings distinguishes malformed preferences from valid large lists.
func TestValidateQuotaSettings(t *testing.T) {
	t.Parallel()
	// Arrange a list that includes more saved subscriptions than could be currently configured.
	many := make([]string, 129)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	for _, tc := range []struct {
		mode  string
		list  []string
		field string
	}{
		{"remaining", nil, ""},
		{"used", many, ""},
		{"USED", nil, fieldDisplayMode},
		{"remaining", []string{""}, fieldDisabledSubscriptions},
		{"remaining", []string{" one"}, fieldDisabledSubscriptions},
		{"remaining", []string{"one", "one"}, fieldDisabledSubscriptions},
	} {
		// Act by validating an effective settings snapshot.
		errs := ValidateSettings(t.Context(), settings.ScopeGlobal, map[string]settings.Value{
			fieldDisplayMode:           settings.StringValue(tc.mode),
			fieldDisabledSubscriptions: settings.StringListValue(tc.list),
		}, nil)

		// Assert validation is attributed to the offending preference, if any.
		if tc.field == "" {
			require.Empty(t, errs)
		} else {
			require.Len(t, errs, 1)
			require.Equal(t, tc.field, errs[0].Field)
		}
	}
}
