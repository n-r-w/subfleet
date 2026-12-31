//go:build !integration

package framing

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRPCRefusalKeepsData verifies that a malformed error cannot be treated as a definite refusal.
func TestRPCRefusalKeepsData(t *testing.T) {
	t.Parallel()
	// Arrange a complete refusal and a contradictory response with both variants.
	original := jsontext.Value(`{"code":-32000,"message":"wrong state!\nsecond line.","data":{"reason":"detail!"}}`)
	refusal := Envelope{
		Version: RPCVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   original,
	}
	both := Envelope{
		Version: RPCVersion,
		ID:      nil,
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{}`),
		Error:   original,
	}

	// Act on the correlated replies.
	_, refusalErr := refusal.Response(TurnSteer)
	_, invalidErr := both.Response(TurnSteer)

	// Assert that only the valid refusal carries a native error classification and retains its full text.
	var native RPCError
	require.ErrorAs(t, refusalErr, &native)
	require.ErrorContains(t, refusalErr, "-32000: wrong state!\nsecond line.\n{\"reason\":\"detail!\"}")
	require.Error(t, invalidErr)
	require.NotErrorAs(t, invalidErr, &native)
}

// errReader returns a fixed error after exhausting its prefix reader.
type errReader struct {
	prefix io.Reader
	err    error
}

// Read drains prefix and then returns err.
func (r *errReader) Read(p []byte) (int, error) {
	n, err := r.prefix.Read(p)
	if errors.Is(err, io.EOF) {
		return n, r.err
	}
	return n, err
}

// TestScanEnvelopes verifies valid envelope forwarding, noise skipping, read errors, and cancellation.
func TestScanEnvelopes(t *testing.T) {
	t.Parallel()
	// Arrange a stream containing non-JSON noise, wrong JSON-RPC version, a versionless frame, and a valid 2.0 frame.
	input := strings.Join([]string{
		"not json",
		`{"jsonrpc":"1.0","method":"ignored"}`,
		`{"id":1,"result":{}}`,
		`{"jsonrpc":"2.0","method":"account/rateLimits/updated","params":{}}`,
	}, "\n") + "\n"
	frames := make(chan Envelope, 4)

	// Act by scanning until EOF.
	err := ScanEnvelopes(t.Context(), strings.NewReader(input), frames)
	close(frames)

	// Assert only the two valid envelopes are forwarded in wire order.
	require.NoError(t, err)
	var got []Envelope
	for frame := range frames {
		got = append(got, frame)
	}
	require.Len(t, got, 2)
	require.Equal(t, jsontext.Value("1"), got[0].ID)
	require.Equal(t, RateLimitsUpdated, got[1].Method)

	// Arrange a failing reader after one valid frame.
	readBoom := errors.New("stdout broken")
	errFrames := make(chan Envelope, 2)

	// Act by scanning the failing reader.
	err = ScanEnvelopes(t.Context(), &errReader{
		prefix: strings.NewReader(`{"jsonrpc":"2.0","id":2,"result":{}}` + "\n"),
		err:    readBoom,
	}, errFrames)

	// Assert the valid frame arrived and the underlying read error was returned.
	require.ErrorIs(t, err, readBoom)
	require.Len(t, errFrames, 1)

	// Arrange a canceled context and an unbuffered channel so forwarding must exit on cancellation.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	unbuffered := make(chan Envelope)

	// Act by scanning with a canceled context.
	err = ScanEnvelopes(cancelCtx, strings.NewReader(`{"jsonrpc":"2.0","id":3,"result":{}}`+"\n"), unbuffered)

	// Assert cancellation exits cleanly without blocking or reporting a read error.
	require.NoError(t, err)
}
