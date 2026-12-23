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
	short := mo.Some(150 * time.Second)
	long := mo.Some(3540 * time.Second)
	for _, tc := range []struct {
		name     string
		policy   WaitPolicy
		added    mo.Option[time.Duration]
		limit    mo.Option[time.Duration]
		fallback time.Duration
	}{
		{"zero", WaitPolicy{}, mo.None[time.Duration](), mo.None[time.Duration](), 1800 * time.Second},
		{"configured only", WaitPolicy{}, mo.Some(2400 * time.Second), mo.Some(2400 * time.Second), 1800 * time.Second},
		{"nonpositive limit", WaitPolicy{}, mo.Some(-time.Second), mo.None[time.Duration](), 1800 * time.Second},
		{"looser ceiling", NewWaitPolicy(short), mo.Some(300 * time.Second), short, 150 * time.Second},
		{"tighter ceiling", NewWaitPolicy(long), mo.Some(240 * time.Second), mo.Some(240 * time.Second), 240 * time.Second},
		{"host only", NewWaitPolicy(long), mo.None[time.Duration](), long, 1800 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by applying the additional ceiling and resolving omitted and explicit durations.
			policy := tc.policy.Tighten(tc.added)
			omitted, omittedErr := policy.Resolve(mo.None[time.Duration]())
			fractional, fractionalErr := policy.Resolve(mo.Some(1500 * time.Millisecond))

			// Assert the policy advertises and uses the same default and preserves explicit durations.
			require.Equal(t, tc.limit, policy.Max())
			require.Equal(t, tc.fallback, policy.Default())
			require.NoError(t, omittedErr)
			require.Equal(t, tc.fallback, omitted)
			require.NoError(t, fractionalErr)
			require.Equal(t, 1500*time.Millisecond, fractional)

			// Act and assert: reject nonpositive inputs; accept the ceiling but not one nanosecond above.
			for _, invalid := range []time.Duration{0, -time.Nanosecond} {
				_, err := policy.Resolve(mo.Some(invalid))
				require.ErrorIs(t, err, WaitTimeoutError{Policy: policy})
			}
			if ceiling, ok := tc.limit.Get(); ok {
				accepted, err := policy.Resolve(mo.Some(ceiling))
				require.NoError(t, err)
				require.Equal(t, ceiling, accepted)
				_, err = policy.Resolve(mo.Some(ceiling + time.Nanosecond))
				require.ErrorIs(t, err, WaitTimeoutError{Policy: policy})
			}
		})
	}
}
