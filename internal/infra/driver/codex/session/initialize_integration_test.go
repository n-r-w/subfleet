//go:build integration

package session

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

// TestInitializeHandshakeOnly verifies Initialize sends initialize and initialized without starting a thread.
func TestInitializeHandshakeOnly(t *testing.T) {
	t.Parallel()

	// Arrange a pipe capturing outbound JSON-RPC lines and a preloaded initialize response.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })

	frames := make(chan framing.Envelope, 1)
	frames <- framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{}`),
		Error:   nil,
	}
	transport := Transport{
		Process: &proc.Process{
			Input:      w,
			Output:     nil,
			LaunchedAt: time.Time{},
		},
		Frames:              frames,
		ReadScanErr:         nil,
		AnswerRequest:       nil,
		OnLoss:              nil,
		OnUsage:             nil,
		OnRateLimits:        nil,
		usageThread:         "",
		usageEpoch:          0,
		pendingUsage:        nil,
		pendingSessionUsage: nil,
		nextID:              0,
		controls:            sessionControls{},
		toolPolicies:        nil,
	}

	// Act by performing the initialize-only handshake.
	err = Initialize(t.Context(), &transport, "test-ver")
	require.NoError(t, err)
	require.NoError(t, w.Close())

	// Assert exactly initialize (with experimentalApi: true) and initialized were written, with no thread/start.
	scanner := bufio.NewScanner(r)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	require.NoError(t, scanner.Err())
	require.Len(t, lines, 2)

	var initReq struct {
		Method string `json:"method"`
		Params struct {
			ClientInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
			Capabilities struct {
				ExperimentalAPI bool `json:"experimentalApi"`
			} `json:"capabilities"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &initReq))
	require.Equal(t, framing.Initialize, initReq.Method)
	require.Equal(t, "subfleet", initReq.Params.ClientInfo.Name)
	require.Equal(t, "test-ver", initReq.Params.ClientInfo.Version)
	require.True(t, initReq.Params.Capabilities.ExperimentalAPI)

	var initializedNotice struct {
		Method string         `json:"method"`
		ID     jsontext.Value `json:"id"`
	}
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &initializedNotice))
	require.Equal(t, framing.Initialized, initializedNotice.Method)
	require.Empty(t, initializedNotice.ID)
}
