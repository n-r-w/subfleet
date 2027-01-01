//go:build !integration

package submission_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedLargeImage forwards the original attachment and preserves the peer's refusal diagnostic.
func TestManagedLargeImage(t *testing.T) {
	t.Parallel()

	// Arrange an idle managed session and a WebP attachment that encodes to more than 16 MiB.
	const imageMIME = "image/webp"
	const attemptID = 5
	data := bytes.Repeat([]byte{0x19, 0x7d, 0xe0}, (4<<20)+1)
	image := chat.Image{
		ID:        "image",
		MediaType: imageMIME,
		Size:      int64(len(data)),
		Width:     0,
		Height:    0,
	}
	var out bytes.Buffer
	var events []uc.DriverEvent
	st := newManagedSteerTestState(false, &out, &events)
	input := uc.Input{
		AttemptID: attemptID,
		Text:      "",
		Frozen:    "",
		Context:   "",
		Trailing:  nil,
		Images:    []chat.ImageInput{{Image: image, Data: data}},
	}

	// Act by submitting the attachment in an ordinary managed prompt.
	ctx := t.Context()
	require.NoError(t, st.Submit(ctx, ctx, "session", input, false))

	// Assert the peer receives the original bytes and type in a single large request.
	require.Greater(t, out.Len(), 16<<20)
	var request struct {
		Params struct {
			Prompt []struct {
				MIME string `json:"mimeType"`
				Data []byte `json:"data"`
			} `json:"prompt"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &request))
	require.Len(t, request.Params.Prompt, 1)
	require.Equal(t, imageMIME, request.Params.Prompt[0].MIME)
	require.True(t, bytes.Equal(data, request.Params.Prompt[0].Data), "attachment bytes changed")

	// Act on the correlated native refusal.
	reply := framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error: jsontext.Value(
			`{"code":-32602,"message":"image/webp not accepted by this model","data":{"limit":"peer"}}`,
		),
	}
	handled, _, err := st.HandleResponse(ctx, reply)

	// Assert target closure precedes rejection, which retains the native details for the same attempt.
	require.NoError(t, err)
	require.True(t, handled)
	require.Len(t, events, 3)
	require.Equal(t, uc.TargetClosed, events[1].Kind)
	rejected := events[2]
	require.Equal(t, uc.SubmissionRejected, rejected.Kind)
	require.EqualValues(t, attemptID, rejected.AttemptID)
	var native framing.RPCError
	require.ErrorAs(t, rejected.Cause, &native)
	require.Equal(t, "image/webp not accepted by this model", native.Message)
	require.JSONEq(t, `{"limit":"peer"}`, string(native.Data))
	require.ErrorContains(t, rejected.Cause, native.Message+"\n"+string(native.Data))
}
