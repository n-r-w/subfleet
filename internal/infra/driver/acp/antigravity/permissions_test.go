//go:build !integration

package antigravity

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
)

// TestResolvePermission verifies interaction_* cancellation with diagnostic and agy.security.warning avoidance.
func TestResolvePermission(t *testing.T) {
	t.Parallel()

	// Arrange an interaction_* user-question permission request.
	interactionReq := requests.PermissionRequest{
		SessionID: "s-1",
		ToolCall: requests.PermissionToolCall{
			ToolCallID: "interaction_ask_42",
			Title:      "Deploy to production?",
			Kind:       "other",
			RawInput:   nil,
		},
		Options: []requests.PermissionOption{
			{OptionID: "opt-yes", Name: "Yes", Kind: "allow_once", Meta: nil},
			{OptionID: "opt-no", Name: "No", Kind: "reject_once", Meta: nil},
		},
	}

	// Act on the interaction_* request.
	decision := resolvePermission(interactionReq)

	// Assert it is never auto-approved and returns a diagnostic summarizing title and options.
	require.Empty(t, decision.OptionID)
	require.Contains(t, decision.Diagnostic, "Deploy to production?")
	require.Contains(t, decision.Diagnostic, "Yes, No")

	// Arrange an ordinary tool permission request where the first allow_once has agy.security.warning.
	warningReq := requests.PermissionRequest{
		SessionID: "s-1",
		ToolCall: requests.PermissionToolCall{
			ToolCallID: "call-7",
			Title:      "Run shell command",
			Kind:       "execute",
			RawInput:   nil,
		},
		Options: []requests.PermissionOption{
			{
				OptionID: "risky-once",
				Name:     "Risky Once",
				Kind:     "allow_once",
				Meta:     jsontext.Value(`{"agy.security.warning":"dangerous"}`),
			},
			{
				OptionID: "safe-always",
				Name:     "Safe Always",
				Kind:     "allow_always",
				Meta:     jsontext.Value(`{"agy.security.warning":false}`),
			},
			{
				OptionID: "safe-once",
				Name:     "Safe Once",
				Kind:     "allow_once",
				Meta:     nil,
			},
		},
	}

	// Act on the warning request.
	decision = resolvePermission(warningReq)

	// Assert the safe allow_once option is preferred over risky allow_once and safe allow_always.
	require.Equal(t, "safe-once", decision.OptionID)
	require.Empty(t, decision.Diagnostic)

	// Arrange a request with only allow_always options (no allow_once).
	alwaysOnlyReq := requests.PermissionRequest{
		SessionID: "s-1",
		ToolCall: requests.PermissionToolCall{
			ToolCallID: "call-8",
			Title:      "Write file",
			Kind:       "edit",
			RawInput:   nil,
		},
		Options: []requests.PermissionOption{
			{
				OptionID: "risky-always",
				Name:     "Allow Always",
				Kind:     "allow_always",
				Meta:     jsontext.Value(`{"agy.security.warning":true}`),
			},
			{
				OptionID: "unmarked-always",
				Name:     "Allow Always (Unmarked)",
				Kind:     "allow_always",
				Meta:     nil,
			},
		},
	}

	// Act and assert Antigravity never falls back to persistent allow_always and cancels instead.
	decision = resolvePermission(alwaysOnlyReq)
	require.Empty(t, decision.OptionID)
	require.Empty(t, decision.Diagnostic)

	// Arrange a request with a warned allow_once and an unmarked allow_always.
	warnedOnceReq := requests.PermissionRequest{
		SessionID: "s-1",
		ToolCall: requests.PermissionToolCall{
			ToolCallID: "call-9",
			Title:      "Destructive action",
			Kind:       "execute",
			RawInput:   nil,
		},
		Options: []requests.PermissionOption{
			{
				OptionID: "warned-once",
				Name:     "Allow Once (Warned)",
				Kind:     "allow_once",
				Meta:     jsontext.Value(`{"agy.security.warning":"unsafe"}`),
			},
			{
				OptionID: "unmarked-always",
				Name:     "Allow Always",
				Kind:     "allow_always",
				Meta:     nil,
			},
		},
	}

	// Act and assert warned allow_once is skipped and unmarked allow_always is not selected (canceled).
	decision = resolvePermission(warnedOnceReq)
	require.Empty(t, decision.OptionID)
	require.Empty(t, decision.Diagnostic)
}
