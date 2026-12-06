//go:build !integration

package readiness

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCheckReadyFooterAndPostStartupScreens verifies footer-scoped readiness without startup checks.
func TestCheckReadyFooterAndPostStartupScreens(t *testing.T) {
	t.Parallel()

	// Arrange representative post-startup Antigravity terminal screens across idle and active states.
	cases := []struct {
		name      string
		screen    string
		wantReady bool
	}{
		{
			name: "idle editor footer",
			screen: "Final answer text.\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"? for shortcuts   auto · Gemini 4 Neon · high\n" +
				"ctx 290k/1m\n",
			wantReady: true,
		},
		{
			name:      "minimal fixture idle editor",
			screen:    "> \n? for shortcuts\n",
			wantReady: true,
		},
		{
			name: "active turn with esc to cancel footer",
			screen: "Working on analysis...\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"esc to cancel   auto · Gemini 4 Neon · high\n",
			wantReady: false,
		},
		{
			name: "model output mentions shortcuts while footer is active",
			screen: "Readiness checks ? for shortcuts in the footer.\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"esc to cancel   auto · Gemini 4 Neon · high\n",
			wantReady: false,
		},
		{
			name: "model output mentions esc to cancel while footer is idle",
			screen: "Active turns render esc to cancel in the footer.\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"? for shortcuts   auto · Gemini 4 Neon · high\n",
			wantReady: true,
		},
		{
			name: "post-startup model output quoting startup blocker does not fail",
			screen: "The error message was Agent Not Found.\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"? for shortcuts   auto · Gemini 4 Neon · high\n",
			wantReady: true,
		},
		{
			name: "post-startup model output quoting startup overlay does not block",
			screen: "During login you may see Signing in... or esc to dismiss.\n" +
				"────────────────────────\n" +
				">\n" +
				"────────────────────────\n" +
				"? for shortcuts   auto · Gemini 4 Neon · high\n",
			wantReady: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by evaluating post-startup readiness with an empty startup log path.
			got, err := CheckReady(tc.screen, "")

			// Assert no error and the expected footer readiness result.
			require.NoError(t, err)
			require.Equal(t, tc.wantReady, got.Ready)
		})
	}
}
