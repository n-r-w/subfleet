//go:build !integration

package submission

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestCatalogFromModels checks native Pi model projection into CatalogSnapshot including ModelOnly and image limits.
func TestCatalogFromModels(t *testing.T) {
	t.Parallel()
	// Arrange reasoning, non-reasoning, model-only, and incomplete Pi model entries.
	var reasoning nativeModel
	reasoning.Provider, reasoning.ID = "anthropic", "claude-sonnet-4"
	reasoning.Input = []string{"text", "image"}
	reasoning.Reasoning = true
	reasoning.Levels = map[string]jsontext.Value{
		"minimal": jsontext.Value("null"),
		"xhigh":   jsontext.Value("true"),
	}
	reasoning.Limits.Images.Message = 3
	reasoning.Limits.Images.Request = 9

	var modelOnly nativeModel
	modelOnly.Provider, modelOnly.ID = "local", "fixed"
	modelOnly.Input = []string{"text"}
	modelOnly.Reasoning = true
	modelOnly.Levels = map[string]jsontext.Value{
		"off":     jsontext.Value("null"),
		"minimal": jsontext.Value("null"),
		"low":     jsontext.Value("null"),
		"medium":  jsontext.Value("null"),
		"high":    jsontext.Value("null"),
	}

	var skipped nativeModel
	skipped.Provider = "incomplete"

	// Act by converting populated and empty lists.
	snap, err := catalogFromModels([]nativeModel{reasoning, modelOnly, skipped})
	_, emptyErr := catalogFromModels([]nativeModel{skipped})

	// Assert valid entries project accurately with ImageKnown=true and empty results return an error.
	require.NoError(t, err)
	require.True(t, snap.ImageKnown)
	require.Equal(t, []chat.Model{
		{
			Name:      "anthropic/claude-sonnet-4",
			Thinking:  []string{"off", "low", "medium", "high", "xhigh"},
			ModelOnly: false,
		},
		{
			Name:      "local/fixed",
			Thinking:  []string{},
			ModelOnly: true,
		},
	}, snap.Models)
	require.Equal(t, chat.ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.Some[int32](3),
		MaxPerRequest: mo.Some[int32](9),
	}, snap.Images["anthropic/claude-sonnet-4"])
	require.Equal(t, chat.ImageLimits{
		Supported:     false,
		MaxPerMessage: mo.None[int32](),
		MaxPerRequest: mo.None[int32](),
	}, snap.Images["local/fixed"])
	require.ErrorContains(t, emptyErr, "no models")
}

// TestRedactDiagnosticAndError checks redaction of secret env values, inline API keys, proofs, and auth headers.
func TestRedactDiagnosticAndError(t *testing.T) {
	t.Parallel()
	// Arrange configured secret/non-secret environment values and both inline API key forms.
	env := map[string]string{
		"PATH":              "/usr/bin:/bin",
		"ANTHROPIC_API_KEY": "env-secret-anthropic-key",
		"GATEWAY_TOKEN":     "env-secret-token-value",
		"AUTH_SECRET":       "env-secret-short",
	}
	extraArgs := []string{
		"--api-key", "inline-sep-secret",
		"--api-key=inline-eq-secret",
	}
	raw := "failed with proof-val using /usr/bin:/bin " +
		"env-secret-anthropic-key env-secret-token-value env-secret-short " +
		"inline-sep-secret inline-eq-secret " +
		"Authorization: Bearer bearer-secret-123 --api-key=flag-secret-1 --api-key flag-secret-2"

	// Act by redacting diagnostic text and errors.
	cleaned := RedactDiagnostic(raw, "proof-val", env, extraArgs)
	redactedErr := RedactError(errors.New(raw), "proof-val", env, extraArgs)
	unchangedErr := RedactError(context.Canceled, "proof-val", env, extraArgs)

	// Assert all secrets are scrubbed while non-secret context and unchanged error identity survive.
	for _, secret := range []string{
		"proof-val",
		"env-secret-anthropic-key",
		"env-secret-token-value",
		"env-secret-short",
		"inline-sep-secret",
		"inline-eq-secret",
		"bearer-secret-123",
		"flag-secret-1",
		"flag-secret-2",
	} {
		require.NotContains(t, cleaned, secret)
		require.NotContains(t, redactedErr.Error(), secret)
	}
	require.Contains(t, cleaned, "/usr/bin:/bin")
	require.ErrorIs(t, unchangedErr, context.Canceled)
}
