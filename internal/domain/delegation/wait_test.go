//go:build !integration

package delegation

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestWaitPolicy checks omitted and explicit timeouts with and without a host ceiling.
func TestWaitPolicy(t *testing.T) {
	t.Parallel()
	// Arrange the zero value and representative declared limits.
	for _, tc := range []struct {
		name     string
		policy   WaitPolicy
		limit    mo.Option[time.Duration]
		fallback time.Duration
	}{
		{"zero", WaitPolicy{}, mo.None[time.Duration](), 1800 * time.Second},
		{"unbounded", NewWaitPolicy(mo.None[time.Duration]()), mo.None[time.Duration](), 1800 * time.Second},
		{"nonpositive limit", NewWaitPolicy(mo.Some(-time.Second)), mo.None[time.Duration](), 1800 * time.Second},
		{"short ceiling", NewWaitPolicy(mo.Some(150 * time.Second)), mo.Some(150 * time.Second), 150 * time.Second},
		{"long ceiling", NewWaitPolicy(mo.Some(3540 * time.Second)), mo.Some(3540 * time.Second), 1800 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by resolving omission and a fractional explicit duration.
			omitted, omittedErr := tc.policy.Resolve(mo.None[time.Duration]())
			fractional, fractionalErr := tc.policy.Resolve(mo.Some(1500 * time.Millisecond))

			// Assert the policy advertises and uses the same default and preserves explicit durations.
			require.Equal(t, tc.limit, tc.policy.Max())
			require.Equal(t, tc.fallback, tc.policy.Default())
			require.NoError(t, omittedErr)
			require.Equal(t, tc.fallback, omitted)
			require.NoError(t, fractionalErr)
			require.Equal(t, 1500*time.Millisecond, fractional)

			// Act and assert: reject nonpositive inputs; accept the ceiling but not one nanosecond above.
			for _, invalid := range []time.Duration{0, -time.Nanosecond} {
				_, err := tc.policy.Resolve(mo.Some(invalid))
				require.ErrorIs(t, err, WaitTimeoutError{Policy: tc.policy})
			}
			if ceiling, ok := tc.limit.Get(); ok {
				accepted, err := tc.policy.Resolve(mo.Some(ceiling))
				require.NoError(t, err)
				require.Equal(t, ceiling, accepted)
				_, err = tc.policy.Resolve(mo.Some(ceiling + time.Nanosecond))
				require.ErrorIs(t, err, WaitTimeoutError{Policy: tc.policy})
			}
		})
	}
}
