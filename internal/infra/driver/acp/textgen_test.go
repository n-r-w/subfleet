//go:build !integration

package acp

import (
	"encoding/json/jsontext"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
)

// textGenCapableMockProfile combines generated Profile and TextGenProfile mocks for delegation tests.
type textGenCapableMockProfile struct {
	*MockProfile
	*MockTextGenProfile
}

// TestServiceCheckTextGen validates profile lookup and optional TextGenProfile eligibility delegation.
func TestServiceCheckTextGen(t *testing.T) {
	t.Parallel()

	// Arrange an ACP service with a baseline profile and a TextGenProfile-capable profile.
	ctrl := gomock.NewController(t)
	baseProfile := NewMockProfile(ctrl)
	checked := textGenCapableMockProfile{
		MockProfile:        NewMockProfile(ctrl),
		MockTextGenProfile: NewMockTextGenProfile(ctrl),
	}
	wantErr := errors.New("conflicting launch flag")
	checkedBackend := policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: []string{"--agent", "other"},
		Env:       nil,
		Settings:  nil,
	}
	checked.MockTextGenProfile.EXPECT().ValidateTextGen(checkedBackend).Return(wantErr)

	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic:     {Label: "generic", DefaultEnv: nil, Profile: baseProfile},
		driver.Antigravity: {Label: "antigravity", DefaultEnv: nil, Profile: checked},
	}, "test")

	// Act by checking an unknown profile, a plain profile, and a TextGenProfile-capable profile.
	unknownErr := svc.CheckTextGen(policy.Backend{
		Driver:    driver.ACP,
		Profile:   "unknown",
		Bin:       "cli",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	genericErr := svc.CheckTextGen(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "cli",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	antigravityErr := svc.CheckTextGen(checkedBackend)

	// Assert unknown profiles fail, plain profiles pass, and TextGenProfile errors propagate.
	require.ErrorContains(t, unknownErr, "unknown ACP profile")
	require.NoError(t, genericErr)
	require.ErrorIs(t, antigravityErr, wantErr)
}

// TestTextGenHandleNotificationDiscardsThoughtChunks checks that unused reasoning deltas never buffer in the coalescer.
func TestTextGenHandleNotificationDiscardsThoughtChunks(t *testing.T) {
	t.Parallel()

	// Arrange a one-shot runner with a coalescer and a large agent_thought_chunk notification.
	coalescer := updates.NewCoalescer(nil, nil, nil)
	coalescer.StreamChunks = true
	runner := &textGenRunner{
		process:       nil,
		profile:       nil,
		session:       nil,
		snapshot:      LaunchSnapshot{},
		timeouts:      timeouts{},
		clientVersion: "",
		nextID:        0,
		coalescer:     coalescer,
		frames:        nil,
		scanDone:      nil,
		stopScan:      nil,
		scanErr:       nil,
	}
	thought := strings.Repeat("r", 4096)
	frame := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      nil,
		Method:  framing.MethodSessionUpdate,
		Params: jsontext.Value(
			`{"sessionId":"sess-tg","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"` +
				thought + `"}}}`,
		),
		Result: nil,
		Error:  nil,
	}

	// Act by delivering 20 thought chunks and checking whether any open block was buffered.
	for range 20 {
		require.NoError(t, runner.handleNotification(frame, true))
	}
	closed := runner.coalescer.CloseStreamedBlock()

	// Assert no reasoning block was opened or buffered in the coalescer.
	require.True(t, closed.IsNone())
	require.Empty(t, runner.coalescer.AccumulatedText())
}

// TestStopReasonDiagnosticTranslatesTerminationReasons checks plain-language stop diagnostics without protocol framing.
func TestStopReasonDiagnosticTranslatesTerminationReasons(t *testing.T) {
	t.Parallel()

	// Arrange representative unexpected ACP stopReason values and stopped flags.
	cases := []struct {
		name       string
		stopReason string
		stopped    bool
		want       string
	}{
		{
			name:       "max_tokens explains output limit",
			stopReason: "max_tokens",
			stopped:    false,
			want:       "model reached its output token limit before finishing",
		},
		{
			name:       "canceled stopReason reports backend cancellation",
			stopReason: submission.StopReasonCancelled,
			stopped:    true,
			want:       "generation was canceled by the backend",
		},
		{
			name:       "refusal reports backend refusal",
			stopReason: submission.StopReasonRefusal,
			stopped:    false,
			want:       "backend refused the prompt",
		},
		{
			name:       "stopped flag falls back to cancellation",
			stopReason: "",
			stopped:    true,
			want:       "generation was canceled by the backend",
		},
		{
			name:       "unknown stopReason falls back to generic stop",
			stopReason: "other_stop",
			stopped:    false,
			want:       "backend stopped before finishing the response",
		},
	}

	for _, tc := range cases {
		// Act by formatting the stop diagnostic.
		got := stopReasonDiagnostic(tc.stopReason, tc.stopped)

		// Assert a plain-language reason without stopReason protocol framing.
		require.Equal(t, tc.want, got, tc.name)
		require.NotContains(t, got, "stopReason", tc.name)
	}
}
