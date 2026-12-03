//go:build !integration

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

// TestResolveInitialCaller checks initial selection in strict and fallback policies.
func TestResolveInitialCaller(t *testing.T) {
	t.Parallel()

	// Arrange two callers and the requests across both policies.
	names := map[string]struct{}{"primary": {}, "reviewer": {}}
	cases := []struct {
		name, requested, resolved string
		strict                    bool
	}{
		{"omitted in strict mode", "", "primary", true},
		{"known in strict mode", "reviewer", "reviewer", true},
		{"unknown in strict mode", "unknown", "", true},
		{"unknown with fallback", "unknown", "primary", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc := New(config.Callers{Default: "primary", Strict: tc.strict, Names: names})

			// Act on the requested caller.
			caller, err := svc.ResolveInitialCaller(tc.requested)

			// Assert the selected label or rejection.
			if tc.resolved == "" {
				require.ErrorContains(t, err, tc.requested)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.resolved, caller)
			}
		})
	}
}
