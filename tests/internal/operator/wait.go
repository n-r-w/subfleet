//go:build integration

package operator

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/itestkit/v2"
)

// StateRequest describes a public HTTP state to observe after Web SSE invalidations.
type StateRequest struct {
	// Stream names a fleet stream opened before the triggering action.
	Stream string `json:"stream"`
	// Request reads the affected state after a wake.
	Request Request `json:"request"`
	// Expected selects the response fields that prove the new state is visible.
	Expected jsontext.Value `json:"expected"`
}

// WaitForState reads immediately and again on each fleet wake until the expected state is visible.
func (s *Streams) WaitForState(ctx context.Context, endpoint string, in StateRequest) (any, error) {
	expected, err := itestkit.DecodeExpectedJSON(in.Expected)
	if err != nil {
		return nil, err
	}
	limit, cancel := context.WithTimeout(ctx, streamReadTimeout)
	defer cancel()
	for {
		actual, err := Call(limit, endpoint, in.Request)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(actual)
		if err != nil {
			return nil, err
		}
		normalized, err := itestkit.DecodeExpectedJSON(raw)
		if err != nil {
			return nil, err
		}
		mismatch := itestkit.MatchExpectedJSON(expected, normalized, itestkit.MatchModePartial)
		if mismatch == nil {
			return actual, nil
		}
		const fleetChanged = "fleet_changed"
		if _, err = s.Read(limit, StreamRead{
			Name:            in.Stream,
			Count:           1,
			Event:           fleetChanged,
			Match:           nil,
			AllowEOF:        false,
			AllowTruncation: false,
		}); err != nil {
			return nil, errors.Join(fmt.Errorf("wait for %s: %w", in.Request.Path, err), mismatch)
		}
	}
}
