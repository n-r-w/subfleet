//go:build !integration

package acp

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestFormatStartupRetryStatus verifies human-readable delay formatting, active-attempt text, and cause normalization.
func TestFormatStartupRetryStatus(t *testing.T) {
	t.Parallel()

	// Arrange representative retry wait and active-attempt events across delay units.
	cases := []struct {
		name  string
		event StartupRetryEvent
		want  string
	}{
		{
			name: "seconds delay with cause",
			event: StartupRetryEvent{
				Attempt:            1,
				NextAttempt:        2,
				MaxAttempts:        4,
				Delay:              2 * time.Second,
				Cause:              errors.New("model catalog unavailable: TLS handshake timeout"),
				DiscardedSessionID: "s1",
			},
			want: "Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout",
		},
		{
			name: "sub-second delay formats milliseconds",
			event: StartupRetryEvent{
				Attempt:            1,
				NextAttempt:        2,
				MaxAttempts:        3,
				Delay:              50 * time.Millisecond,
				Cause:              errors.New("model catalog unavailable: session did not advertise any models"),
				DiscardedSessionID: "",
			},
			want: "Retrying startup (2/3 in 50ms) · model catalog unavailable: session did not advertise any models",
		},
		{
			name: "minute-plus delay formats minutes and seconds",
			event: StartupRetryEvent{
				Attempt:            2,
				NextAttempt:        3,
				MaxAttempts:        4,
				Delay:              75 * time.Second,
				Cause:              errors.New("model catalog unavailable: TLS handshake timeout"),
				DiscardedSessionID: "",
			},
			want: "Retrying startup (3/4 in 1m 15s) · model catalog unavailable: TLS handshake timeout",
		},
		{
			name: "active retry attempt omits delay countdown and normalizes multiline cause",
			event: StartupRetryEvent{
				Attempt:            1,
				NextAttempt:        2,
				MaxAttempts:        4,
				Delay:              0,
				Cause:              errors.New("model catalog\n  unavailable:\tTLS timeout\n"),
				DiscardedSessionID: "",
			},
			want: "Retrying startup (2/4) · model catalog unavailable: TLS timeout",
		},
		{
			name: "nil cause omits trailing colon",
			event: StartupRetryEvent{
				Attempt:            1,
				NextAttempt:        2,
				MaxAttempts:        4,
				Delay:              4 * time.Second,
				Cause:              nil,
				DiscardedSessionID: "",
			},
			want: "Retrying startup (2/4 in 4s)",
		},
	}

	// Act and assert each formatted status matches the expected operator-facing text.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, formatStartupRetryStatus(tc.event))
		})
	}
}
