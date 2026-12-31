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

// promptImageOmissionNotice is the verbatim Pi diagnostic for an omitted inline image.
const promptImageOmissionNotice = "[Image omitted: could not be converted to a supported inline image format.]"

// TestManagedPromptImageOmission checks that the started ACK arms one diagnostic on the live attempt.
func TestManagedPromptImageOmission(t *testing.T) {
	t.Parallel()
	// Arrange a pending image-bearing prompt with a started response.
	const text = "inspect this"
	events := make(chan uc.DriverEvent, 4)
	transport := NewTransport(nil, nil, 1, false, events)
	transport.Attach(launch.Extension{}, "", false)
	stream := NewStream(SettlementCallbacks{
		Reset:       func() {},
		AdvanceTurn: nil,
		Observe:     nil,
		Settle:      nil,
	})
	call, err := newRPCCall(framing.CommandPrompt, text, "", "")
	require.NoError(t, err)
	call.attemptID = 9
	call.command.Images = []framing.Image{{Type: imageBlock, MIME: "image/svg+xml", Data: []byte("<svg/>")}}
	transport.pending.Store(call)
	ack := fmt.Sprintf(
		`{"type":"response","id":%q,"success":true,"data":{"disposition":"started"}}`,
		call.command.ID,
	)
	observed := make(chan error, 1)

	// Act by consuming and accepting the started response.
	go func() {
		record, _ := framing.DecodeEnvelope([]byte(ack))
		observed <- stream.Consume(t.Context(), transport, []byte(ack), record, nil)
	}()
	accepted := <-events
	require.Equal(t, uc.TurnAccepted, accepted.Kind)
	accepted.Ack <- nil
	require.NoError(t, <-observed)
	require.NoError(t, <-call.reply)

	// Assert the live attempt tracks the expected prompt echo.
	require.True(t, stream.active)
	require.Equal(t, promptEcho{
		text:   text,
		skill:  nativeCommand{},
		images: 1,
	}, stream.turn.input)

	// Act by consuming a user echo with an omitted image.
	record := imageEchoRecord(t, text+"\n\n"+promptImageOmissionNotice, nil)
	observe := func(ctx context.Context, s *Stream, r framing.Envelope) error {
		return s.ObserveRecord(ctx, transport, r)
	}
	require.NoError(t, stream.Consume(t.Context(), transport, nil, record, observe))

	// Assert omission is diagnostic output on the already accepted ordinary attempt, not a delivery outcome.
	require.Len(t, events, 1)
	event := <-events
	require.Equal(t, uc.Output, event.Kind)
	require.Equal(t, accepted.AttemptID, event.AttemptID)
	require.Equal(t, execution.Diagnostic, event.Progress.MustGet().Kind)
	require.Equal(t, promptImageOmissionNotice, event.Progress.MustGet().Text)
	require.True(t, stream.active)

	// Act by consuming a second user echo with the same notice.
	require.NoError(t, stream.Consume(t.Context(), transport, nil, record, observe))
	// Assert the diagnostic is not repeated and the turn is still live.
	require.Empty(t, events)
	require.True(t, stream.active)
}

// TestPromptOmission checks ordinary and skill echo matching, quoted notices, and unrelated user messages.
func TestPromptOmission(t *testing.T) {
	t.Parallel()
	const (
		body              = "inspect this"
		skillInput        = "/skill:review " + body
		noticeSuffix      = "\n\n" + promptImageOmissionNotice
		expansion         = "<skill name=\"review\" location=\"/review\">\nInstructions\n</skill>\n\n" + body
		embeddedExpansion = "<skill name=\"review\" location=\"/review\">\nExample:\n</skill>\n" +
			"More rules\n</skill>\n\n" + body
	)
	for _, tc := range []struct {
		name, sent, echo, want string
		skill, intact          bool
	}{
		{"ordinary", body, body + noticeSuffix, promptImageOmissionNotice, false, false},
		{"verified skill", skillInput, expansion + noticeSuffix, promptImageOmissionNotice, true, false},
		{"skill with embedded tag", skillInput, embeddedExpansion + noticeSuffix, promptImageOmissionNotice, true, false},
		{"quoted notice", body + noticeSuffix, body + noticeSuffix, "", false, true},
		{"other message", body, "another message" + noticeSuffix, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an expected echo and a first user message with Pi's notice text.
			var skill nativeCommand
			if tc.skill {
				skill = nativeCommand{
					Name:        "skill:review",
					Source:      skillSource,
					Description: "",
					SourceInfo: struct {
						Path string `json:"path"`
					}{Path: "/review"},
				}
			}
			var images []framing.Image
			if tc.intact {
				images = []framing.Image{{Type: imageBlock, MIME: "image/svg+xml", Data: []byte("<svg/>")}}
			}
			turn := managedTurn{
				attempt: 0,
				message: 0,
				answer:  "",
				input: promptEcho{
					text:   tc.sent,
					skill:  skill,
					images: 1,
				},
			}

			// Act on the first user message.
			first := turn.promptOmission(imageEchoRecord(t, tc.echo, images))
			// Assert only correlated omissions report the notice.
			require.Equal(t, tc.want, first)

			// Act on a later echo that would match an ordinary or expanded skill prompt.
			next := body + noticeSuffix
			if tc.skill {
				next = tc.echo
			}
			second := turn.promptOmission(imageEchoRecord(t, next, nil))
			// Assert that even an unrelated first user message consumes the expected echo.
			require.Empty(t, second)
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
