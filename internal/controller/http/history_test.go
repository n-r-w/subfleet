//go:build !integration

package http

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// TestSelectHistoryMedia verifies defaults, wildcards, quality and explicit exclusions.
func TestSelectHistoryMedia(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		accept []string
		want   string
	}{
		{name: "default", accept: nil, want: "application/x-ndjson"},
		{name: "wildcard", accept: []string{"*/*"}, want: "application/x-ndjson"},
		{name: "live", accept: []string{"text/event-stream, */*"}, want: "text/event-stream"},
		{
			name:   "weighted",
			accept: []string{"text/event-stream;q=0.1", "application/x-ndjson;q=0.8"},
			want:   "application/x-ndjson",
		},
		{name: "excluded", accept: []string{"text/event-stream;q=0, */*"}, want: "application/x-ndjson"},
		{name: "unacceptable", accept: []string{"text/event-stream;q=0, application/json"}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the request's declared preferences.
			accept := tc.accept

			// Act by negotiating the available representations.
			got := selectHistoryMedia(accept)

			// Assert the representation selected by those preferences.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestParseSequencePreservesNumericCause distinguishes parser failures from a valid negative integer.
func TestParseSequencePreservesNumericCause(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value string
		cause error
	}{
		{value: "not-a-number", cause: strconv.ErrSyntax},
		{value: "9223372036854775808", cause: strconv.ErrRange},
		{value: "-1", cause: nil},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Parallel()
			// Arrange the original parser result for the supplied cursor.
			_, parseErr := strconv.ParseInt(tc.value, 10, 64)

			// Act by validating the Operator cursor.
			_, err := parseSequence(tc.value, "after_seq")

			// Assert parse failures retain the original NumError, unlike a parsed negative value.
			require.Error(t, err)
			var numeric *strconv.NumError
			if tc.cause == nil {
				require.NoError(t, parseErr)
				require.NotErrorAs(t, err, &numeric)
				return
			}
			require.ErrorIs(t, err, tc.cause)
			require.ErrorAs(t, err, &numeric)
			require.Equal(t, parseErr, numeric)
		})
	}
}

// TestLiveHistorySendsKeepalive verifies silence at the committed tail produces a comment rather than an event.
func TestLiveHistorySendsKeepalive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an idle stream whose next read waits for the bounded observation context.
		stream := NewMockHistoryStream(gomock.NewController(t))
		stream.EXPECT().Next(gomock.Any()).DoAndReturn(func(ctx context.Context) (state.HistoryEvent, error) {
			<-ctx.Done()
			return state.HistoryEvent{}, ctx.Err()
		})

		// Act by waiting for the next SSE frame under the fake clock.
		frame, err := historyFrame(t.Context(), stream, true)

		// Assert a comment has no event ID and cannot advance the resume cursor.
		require.NoError(t, err)
		require.Equal(t, ": keepalive\n\n", string(frame))
	})
}
