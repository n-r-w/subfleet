//go:build !integration

package submission

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedPromptImageOmission reports only omissions from the first user echo of a started prompt.
func TestManagedPromptImageOmission(t *testing.T) {
	t.Parallel()
	const (
		omission          = "[Image omitted: could not be converted to a supported inline image format.]"
		expansion         = "<skill name=\"review\" location=\"/review\">\nInstructions\n</skill>\n\ninspect this"
		embeddedExpansion = "<skill name=\"review\" location=\"/review\">\nExample:\n</skill>\n" +
			"More rules\n</skill>\n\ninspect this"
	)
	for _, tc := range []struct {
		name, sent, echo          string
		skill, intact, diagnostic bool
	}{
		{"ordinary", "inspect this", "inspect this\n\n" + omission, false, false, true},
		{"verified skill", "/skill:review inspect this", expansion + "\n\n" + omission, true, false, true},
		{
			"skill with embedded tag", "/skill:review inspect this",
			embeddedExpansion + "\n\n" + omission, true, false, true,
		},
		{"quoted notice", "inspect this\n\n" + omission, "inspect this\n\n" + omission, false, true, false},
		{"other message", "inspect this", "another message\n\n" + omission, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a correlated prompt ACK and a later user message with the same notice.
			events := make(chan uc.DriverEvent, 4)
			transport := NewTransport(nil, nil, 1, events)
			transport.Attach(launch.Extension{}, "", false)
			stream := NewStream(SettlementCallbacks{
				Reset:       func() {},
				AdvanceTurn: nil,
				Observe:     nil,
				Settle:      nil,
			})
			call, err := newRPCCall(framing.CommandPrompt, tc.sent, "", "")
			require.NoError(t, err)
			call.attemptID = 9
			call.command.Images = []framing.Image{{Type: "image", MIME: "image/svg+xml", Data: []byte("<svg/>")}}
			if tc.skill {
				require.NoError(
					t,
					json.Unmarshal(
						[]byte(`{"name":"skill:review","source":"skill","sourceInfo":{"path":"/review"}}`),
						&call.promptSkill,
					),
				)
			}
			transport.pending.Store(call)
			ack := fmt.Sprintf(
				`{"type":"response","id":%q,"success":true,"data":{"disposition":"started"}}`,
				call.command.ID,
			)
			observed := make(chan error, 1)
			go func() {
				record, _ := framing.DecodeEnvelope([]byte(ack))
				observed <- stream.Consume(t.Context(), transport, []byte(ack), record, nil)
			}()
			accepted := <-events
			require.Equal(t, uc.TurnAccepted, accepted.Kind)
			accepted.Ack <- nil
			require.NoError(t, <-observed)
			require.NoError(t, <-call.reply)
			var images []framing.Image
			if tc.intact {
				images = call.command.Images
			}

			// Act by observing the first user message, then another user message during the turn.
			for _, record := range []framing.Envelope{
				imageEchoRecord(t, tc.echo, images),
				imageEchoRecord(t, tc.sent+"\n\n"+omission, nil),
			} {
				require.NoError(t, stream.Consume(t.Context(), transport, nil, record,
					func(ctx context.Context, s *Stream, r framing.Envelope) error {
						return s.ObserveRecord(ctx, transport, r)
					}))
			}
			// Assert the original diagnostic is emitted once on the same live attempt.
			if tc.diagnostic {
				require.Len(t, events, 1)
				event := <-events
				require.Equal(t, call.attemptID, event.AttemptID)
				require.Equal(t, execution.Diagnostic, event.Progress.MustGet().Kind)
				require.Equal(t, omission, event.Progress.MustGet().Text)
			}
			require.True(t, stream.active)
			require.Empty(t, events)
		})
	}
}

// TestMatchesSteerNormalization checks ordered Pi proof for changed image slots and no proof for untouched slots.
func TestMatchesSteerNormalization(t *testing.T) {
	t.Parallel()
	// Arrange adjacent conversion and resize slots with the same output dimensions and one unchanged slot.
	const (
		body      = "inspect these"
		bmp       = "image/bmp"
		webp      = "image/webp"
		pngMIME   = "image/png"
		converted = "[Image converted from image/bmp to image/png.]"
		resized   = "[Image: original 3000x150, displayed at 2000x100. " +
			"Multiply coordinates by 1.50 to map to original image.]"
	)
	var raster bytes.Buffer
	require.NoError(t, png.Encode(&raster, image.NewGray(image.Rect(0, 0, 2000, 100))))
	normalized := framing.Image{
		Type: "image",
		MIME: pngMIME,
		Data: raster.Bytes(),
	}
	original := []framing.Image{
		{Type: "image", MIME: bmp, Data: []byte{1}},
		{Type: "image", MIME: webp, Data: []byte{2}},
		normalized,
	}
	delivered := []framing.Image{normalized, normalized, normalized}
	mutated := []framing.Image{normalized, {Type: "image", MIME: pngMIME, Data: []byte{0}}, normalized}
	for _, tc := range []struct {
		name, text string
		images     []framing.Image
		dimensions []imageDimensions
		want       bool
	}{
		{"exact", body, original, nil, true},
		{"unknown source", body + "\n\n" + converted + "\n" + resized, delivered, []imageDimensions{{}, {}, {}}, true},
		{
			"conversion and resize", body + "\n\n" + converted + "\n" + resized + "\n" + resized, delivered,
			[]imageDimensions{{}, {}, {}},
			true,
		},
		{
			"swapped source", body + "\n\n" + converted + "\n" + resized, delivered,
			[]imageDimensions{{}, {Width: 150, Height: 3000}, {}},
			true,
		},
		{
			"wrong source", body + "\n\n" + converted + "\n" + resized, delivered,
			[]imageDimensions{{}, {Width: 4000, Height: 150}, {}},
			false,
		},
		{"out of order", body + "\n\n" + resized + "\n" + converted, delivered, []imageDimensions{{}, {}, {}}, false},
		{
			"leftover hint", body + "\n\n" + converted + "\n" + converted + "\n" + resized, delivered,
			[]imageDimensions{{}, {}, {}},
			false,
		},
		{"unexplained mutation", body + "\n\n" + converted + "\n" + resized, mutated, []imageDimensions{{}, {}, {}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by matching the user echo with the original wire images.
			got, omission := matchesSteer(imageEchoRecord(t, tc.text, tc.images), body, original, tc.dimensions)
			// Assert every changed slot has its own compatible evidence and no hints remain.
			require.Equal(t, tc.want, got)
			require.Empty(t, omission)
		})
	}
}

// imageEchoRecord constructs the Pi user message start with text followed by image blocks.
func imageEchoRecord(t *testing.T, text string, images []framing.Image) framing.Envelope {
	t.Helper()
	blocks := []any{map[string]string{"type": "text", "text": text}}
	for _, part := range images {
		blocks = append(blocks, part)
	}
	raw, err := json.Marshal(map[string]any{"role": "user", "content": blocks})
	require.NoError(t, err)
	return steerRecord(t, `{"type":"message_start","message":`+string(raw)+`}`)
}
