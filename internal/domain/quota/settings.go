package quota

import (
	"context"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// settingsNamespace identifies the shared quota preferences.
const settingsNamespace settings.Namespace = "quota"

// Quota preference field identifiers.
const (
	fieldDisplayMode           = "display_mode"
	fieldDisabledSubscriptions = "disabled_subscriptions"
)

// SettingsNamespaceSpec defines the shared quota preferences and their defaults.
func SettingsNamespaceSpec() settings.NamespaceSpec {
	return settings.NamespaceSpec{
		Namespace: settingsNamespace,
		Fields: []settings.FieldSpec{
			{
				Key:                  fieldDisplayMode,
				Kind:                 settings.KindString,
				Default:              settings.StringValue(string(DisplayModeRemaining)),
				AllowProjectOverride: false,
				AllowEmpty:           false,
				MaxLength:            0,
			},
			{
				Key: fieldDisabledSubscriptions, Kind: settings.KindStringList, Default: settings.StringListValue(nil),
				AllowProjectOverride: false, AllowEmpty: true, MaxLength: 0,
			},
		},
	}
}

// ValidateSettings validates effective display and visibility preferences.
func ValidateSettings(
	_ context.Context,
	_ settings.Scope,
	effective, _ map[string]settings.Value,
) []settings.FieldError {
	var errs []settings.FieldError
	mode := DisplayMode(effective[fieldDisplayMode].String)
	if mode != DisplayModeRemaining && mode != DisplayModeUsed {
		errs = append(errs, settings.FieldError{
			Field:   fieldDisplayMode,
			Message: invalidMode,
		})
	}
	ids := effective[fieldDisabledSubscriptions].StringList
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		_, duplicate := seen[id]
		switch {
		case id == "" || strings.TrimSpace(id) != id:
			return append(errs, settings.FieldError{
				Field:   fieldDisabledSubscriptions,
				Message: invalidSubscriptionID,
			})
		case duplicate:
			return append(
				errs,
				settings.FieldError{
					Field:   fieldDisabledSubscriptions,
					Message: duplicateSubscriptionID,
				},
			)
		}
		seen[id] = struct{}{}
	}
	return errs
}

// Diagnostics for invalid quota preferences.
const (
	invalidMode             = "display mode must be " + string(DisplayModeRemaining) + " or " + string(DisplayModeUsed)
	invalidSubscriptionID   = "subscription IDs must be non-empty and have no surrounding whitespace"
	duplicateSubscriptionID = "subscription IDs must not repeat"
)
