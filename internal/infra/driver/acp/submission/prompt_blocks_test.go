//go:build !integration

package submission_test

import (
	"bytes"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// wirePromptBlock captures one decoded ACP session/prompt content block for wire-order assertions.
type wirePromptBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
	MIME string `json:"mimeType"`
}

// decodePromptBlocks decodes the first JSON-RPC session/prompt frame from raw and returns its prompt blocks.
func decodePromptBlocks(t *testing.T, raw []byte) []wirePromptBlock {
	t.Helper()
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	var req struct {
		Params struct {
			Prompt []wirePromptBlock `json:"prompt"`
		} `json:"params"`
	}
	require.NoError(t, json.Unmarshal(line, &req))
	return req.Params.Prompt
}

// TestManagedPromptBlockOrderingAndSeparators verifies that managed ACP prompts place user content
// before system instructions and separate adjacent text blocks with blank lines.
func TestManagedPromptBlockOrderingAndSeparators(t *testing.T) {
	t.Parallel()

	// Arrange prompt content and instruction delivery modes.
	const pngMIME = "image/png"
	img := chat.Image{
		ID:        "img-1",
		MediaType: pngMIME,
		Size:      4,
		Width:     1,
		Height:    1,
	}
	png := chat.ImageInput{
		Image: img,
		Data:  []byte("png!"),
	}

	cases := []struct {
		name         string
		nativePrompt bool
		instructions string
		input        executionuc.Input
		want         []wirePromptBlock
	}{
		{
			name:         "leading skill with arguments, image, fallback instructions, and context",
			nativePrompt: false,
			instructions: "standing rules",
			input: executionuc.Input{
				Trailing:  nil,
				Images:    []chat.ImageInput{png},
				AttemptID: 1,
				Text:      "/check-instructions review this",
				Context:   "workflow guidance",
			},
			want: []wirePromptBlock{
				{Type: "text", Text: "/check-instructions review this", MIME: ""},
				{Type: "image", Text: "", MIME: pngMIME},
				{
					Type: "text",
					Text: "\n\n<system_instructions>\nstanding rules\n\nworkflow guidance\n</system_instructions>",
					MIME: "",
				},
			},
		},
		{
			name:         "bare leading skill without arguments",
			nativePrompt: true,
			instructions: "native rules",
			input: executionuc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 2,
				Text:      "/check-instructions",
				Context:   "workflow guidance",
			},
			want: []wirePromptBlock{
				{Type: "text", Text: "/check-instructions", MIME: ""},
				{Type: "text", Text: "\n\n<system_instructions>\nworkflow guidance\n</system_instructions>", MIME: ""},
			},
		},
		{
			name:         "fallback standing instructions with empty context avoids trailing blank lines",
			nativePrompt: false,
			instructions: "standing rules",
			input: executionuc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 3,
				Text:      "hello",
				Context:   "",
			},
			want: []wirePromptBlock{
				{Type: "text", Text: "hello", MIME: ""},
				{Type: "text", Text: "\n\n<system_instructions>\nstanding rules\n</system_instructions>", MIME: ""},
			},
		},
		{
			name:         "image-only message places image first and omits leading separator before instructions",
			nativePrompt: true,
			instructions: "",
			input: executionuc.Input{
				Trailing:  nil,
				Images:    []chat.ImageInput{png},
				AttemptID: 4,
				Text:      "",
				Context:   "workflow guidance",
			},
			want: []wirePromptBlock{
				{Type: "image", Text: "", MIME: pngMIME},
				{Type: "text", Text: "<system_instructions>\nworkflow guidance\n</system_instructions>", MIME: ""},
			},
		},
		{
			name:         "grouped ordinary messages separate consecutive text blocks and trailing instructions",
			nativePrompt: true,
			instructions: "",
			input: executionuc.Input{
				Trailing: []executionuc.Prompt{
					{Text: "", Images: []chat.ImageInput{png}},
					{Text: "last", Images: nil},
				},
				Images:    nil,
				AttemptID: 5,
				Text:      "first",
				Context:   "workflow guidance",
			},
			want: []wirePromptBlock{
				{Type: "text", Text: "Message 1:\nfirst", MIME: ""},
				{Type: "text", Text: "\n\nMessage 2:\n", MIME: ""},
				{Type: "image", Text: "", MIME: pngMIME},
				{Type: "text", Text: "\n\nMessage 3:\nlast", MIME: ""},
				{Type: "text", Text: "\n\n<system_instructions>\nworkflow guidance\n</system_instructions>", MIME: ""},
			},
		},
		{
			name:         "empty prompt without instructions still emits one empty text block",
			nativePrompt: true,
			instructions: "",
			input: executionuc.Input{
				Trailing:  nil,
				Images:    nil,
				AttemptID: 6,
				Text:      "",
				Context:   "",
			},
			want: []wirePromptBlock{
				{Type: "text", Text: "", MIME: ""},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a managed ACP submission state with the case's instruction delivery mode.
			var out bytes.Buffer
			var events []executionuc.DriverEvent
			st := newManagedSteerTestState(true, &out, &events)
			st.NativePrompt = tc.nativePrompt
			st.Instructions = tc.instructions

			// Act by submitting the managed prompt.
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", tc.input, false))

			// Assert the serialized ACP prompt blocks preserve offset-0 user text and clean delimiters.
			require.Equal(t, tc.want, decodePromptBlocks(t, out.Bytes()))
		})
	}
}

// TestDelegatedFirstPromptCommandOmitsInstructions verifies that recognized delegated commands
// remain bare single-block prompts without system instructions.
func TestDelegatedFirstPromptCommandOmitsInstructions(t *testing.T) {
	t.Parallel()

	// Arrange a delegated ACP submission state with non-native standing instructions.
	var out bytes.Buffer
	var events []executionuc.DriverEvent
	st := newManagedSteerTestState(false, &out, &events)
	st.Managed = false
	st.NativePrompt = false
	st.Instructions = "standing rules"
	st.Classify = submission.StandardClassify

	// Act by submitting a recognized native command on the first turn.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 10,
		Text:      "/compact",
		Context:   "workflow guidance",
	}, true))

	// Assert the command is sent alone without prepended or appended instructions.
	require.Equal(t, []wirePromptBlock{
		{Type: "text", Text: "/compact", MIME: ""},
	}, decodePromptBlocks(t, out.Bytes()))
}
