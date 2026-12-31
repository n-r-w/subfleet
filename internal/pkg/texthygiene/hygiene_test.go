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
	got := RedactLongBase64(input)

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
