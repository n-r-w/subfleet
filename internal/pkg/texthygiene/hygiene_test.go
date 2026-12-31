//go:build !integration

package texthygiene

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSanitizeRedactsBinaryAndProtocolTokens checks inline data URIs, structured JSON media, and Subfleet tokens.
func TestSanitizeRedactsBinaryAndProtocolTokens(t *testing.T) {
	t.Parallel()
	// Arrange mixed text with data URI, JSON media object, orchestrator_token field, and bare sfo_ token.
	input := strings.Join([]string{
		"Preview data:image/png;base64,iVBORw0KGgoAAAANSUhEUg== here",
		`{"type":"image","data":"AAAA1234==","note":"keep"}`,
		`orchestrator_token="secret-val" and sfo_abc123_XYZ`,
	}, "\n")

	// Act by sanitizing the input.
	got := Sanitize(input)

	// Assert binary payloads and protocol tokens are replaced while regular prose stays intact.
	require.Contains(t, got, "Preview "+BinaryOmitted+" here")
	require.Contains(t, got, `{"type":"image","data":"`+BinaryOmitted+`","note":"keep"}`)
	require.Contains(t, got, ProtocolOmitted+" and "+ProtocolOmitted)
	require.NotContains(t, got, "iVBORw0KGgo")
	require.NotContains(t, got, "AAAA1234")
	require.NotContains(t, got, "secret-val")
	require.NotContains(t, got, "sfo_abc123_XYZ")
}

// TestRedactLongBase64 checks that raw base64 chunks of 512+ chars are redacted while shorter tokens remain intact.
func TestRedactLongBase64(t *testing.T) {
	t.Parallel()
	// Arrange one short token (511 chars) and one long base64 payload (512 chars) alongside prose.
	shortChunk := strings.Repeat("A", 511)
	longChunk := strings.Repeat("B", 510) + "=="
	input := "before " + shortChunk + " middle " + longChunk + " after"

	// Act by redacting long raw base64 chunks.
	got := redactLongBase64(input)

	// Assert the 511-char chunk is preserved and the 512-char chunk is replaced with BinaryOmitted.
	require.Equal(t, "before "+shortChunk+" middle "+BinaryOmitted+" after", got)
}

// TestRedactBinaryObject checks in-place redaction of decoded media maps without touching non-media objects.
func TestRedactBinaryObject(t *testing.T) {
	t.Parallel()
	// Arrange one media object and one regular object.
	media := map[string]any{"type": "audio", "data": "UklGRg=="}
	regular := map[string]any{"type": "text", "data": "hello"}

	// Act by redacting both maps in place.
	RedactBinaryObject(media)
	RedactBinaryObject(regular)

	// Assert only the media object's data field was replaced.
	require.Equal(t, BinaryOmitted, media["data"])
	require.Equal(t, "hello", regular["data"])
}

// TestSanitizeRedactsMarkdownWrappedProtocolTokens checks sfo_ tokens wrapped in underscores without eating emphasis.
func TestSanitizeRedactsMarkdownWrappedProtocolTokens(t *testing.T) {
	t.Parallel()
	// Arrange bare, assignment, and Markdown underscore-wrapped 16-hex bearers.
	const bearer = "sfo_0123456789abcdef"
	input := strings.Join([]string{
		"Bare " + bearer + " token",
		"orchestrator_token=" + bearer,
		"Emphasized _" + bearer + "_ and __" + bearer + "__ in prose",
	}, "\n")

	// Act by sanitizing the input.
	got := Sanitize(input)

	// Assert every bearer form is redacted while surrounding Markdown underscores remain intact.
	require.NotContains(t, got, bearer)
	require.NotContains(t, got, "0123456789abcdef")
	require.Contains(t, got, "Bare "+ProtocolOmitted+" token")
	require.Contains(t, got, "Emphasized _"+ProtocolOmitted+"_ and __"+ProtocolOmitted+"__ in prose")
}

// TestSanitizeRedactsOmittedTypeDataURI checks base64 data URIs with an omitted media type.
func TestSanitizeRedactsOmittedTypeDataURI(t *testing.T) {
	t.Parallel()
	// Arrange a short (<512 char) base64 data URI without an explicit media type.
	const uriPayload = "iVBORw0KGgoOmittedType=="
	input := "Attach data:;base64," + uriPayload + " for repro."

	// Act by sanitizing the text.
	got := Sanitize(input)

	// Assert the payload is removed while surrounding prose stays verbatim.
	require.NotContains(t, got, uriPayload)
	require.Equal(t, "Attach "+BinaryOmitted+" for repro.", got)
}

// TestSanitizeEmbeddedRedactsStructuredMediaURIsTokensAndLongBase64 checks one-pass embedded redaction.
func TestSanitizeEmbeddedRedactsStructuredMediaURIsTokensAndLongBase64(t *testing.T) {
	t.Parallel()
	// Arrange inline prose JSON, nested array JSON, fenced multiline JSON, data URI, token, and long base64.
	const (
		inlinePayload = "iVBORw0KGgoInlinePNG=="
		nestedPayload = "iVBORw0KGgoNestedPNG=="
		fencedPayload = "iVBORw0KGgoFencedPNG=="
		uriPayload    = "iVBORw0KGgoDataURI=="
		bearer        = "sfo_0123456789abcdef"
	)
	rawBase64 := strings.Repeat("C", 520)
	input := strings.Join([]string{
		`See {"type":"image","data":"` + inlinePayload + `","note":"keep"} in this trace.`,
		`[{"type":"audio","data":"` + nestedPayload + `"}]`,
		"Payload snippet:",
		"```json",
		"{",
		`  "type": "image",`,
		`  "data": "` + fencedPayload + `",`,
		`  "orchestrator_token": "` + bearer + `"`,
		"}",
		"```",
		"Preview data:image/png;base64," + uriPayload + " and " + rawBase64,
		"Please inspect.",
	}, "\n")

	// Act by sanitizing embedded media, URIs, tokens, and long base64 in one pass.
	got := SanitizeEmbedded(input)

	// Assert payloads and tokens are redacted while surrounding prose and code fences stay intact.
	require.NotContains(t, got, inlinePayload)
	require.NotContains(t, got, nestedPayload)
	require.NotContains(t, got, fencedPayload)
	require.NotContains(t, got, uriPayload)
	require.NotContains(t, got, bearer)
	require.NotContains(t, got, rawBase64)
	require.Contains(t, got, `See {"type":"image","data":"`+BinaryOmitted+`","note":"keep"} in this trace.`)
	require.Contains(t, got, `[{"type":"audio","data":"`+BinaryOmitted+`"}]`)
	require.Contains(
		t,
		got,
		"```json\n{\n  \"type\": \"image\",\n  \"data\": \""+BinaryOmitted+"\",\n  "+ProtocolOmitted+"\n}\n```",
	)
	require.Contains(t, got, "Preview "+BinaryOmitted+" and "+BinaryOmitted)
	require.Contains(t, got, "Please inspect.")
}

// TestStripPlaceholdersRemovesProducerOwnedMarkers verifies both redaction markers are stripped cleanly.
func TestStripPlaceholdersRemovesProducerOwnedMarkers(t *testing.T) {
	t.Parallel()
	// Arrange text combining both producer-owned redaction placeholders and real prose.
	input := "before " + BinaryOmitted + " middle " + ProtocolOmitted + " after"

	// Act by stripping redaction placeholders.
	got := StripPlaceholders(input)

	// Assert placeholders are removed while surrounding text remains intact.
	require.Equal(t, "before  middle  after", got)
}
