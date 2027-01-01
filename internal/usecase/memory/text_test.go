//go:build !integration

package memory

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/n-r-w/subfleet/internal/controller/web"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// TestFoldRune checks canonical ASCII representatives including cycles extending beyond ASCII.
func TestFoldRune(t *testing.T) {
	t.Parallel()
	for r := range rune(utf8.RuneSelf) {
		// Arrange the reference minimum over the entire simple fold cycle.
		want := r
		for n := unicode.SimpleFold(r); n != r; n = unicode.SimpleFold(n) {
			want = min(want, n)
		}
		// Act and assert equivalence for each ASCII input.
		require.Equal(t, want, foldRune(r))
	}
	require.Equal(t, "KKKSSS", foldText("KkKSsſ"))
}

// TestLiteralSnippet checks exact case-folded matching and UTF-16 ranges for supplementary characters.
func TestLiteralSnippet(t *testing.T) {
	t.Parallel()
	// Arrange Cyrillic matches with an adjacent supplementary-plane character.
	text := "😀 ПрИвЕт.* / ПРИВЕТ.*"
	// Act by searching for the literal suffix, not a regular expression.
	snippet, ranges := literalSnippet(text, "привет.*")
	// Assert both ranges count UTF-16 code units within the snippet.
	require.Equal(t, text, snippet)
	require.Equal(t, []web.MatchRange{{Start: 3, End: 11}, {Start: 14, End: 22}}, ranges)
	// Act and assert syntax-looking punctuation stays literal and empty input is not a match.
	_, missing := literalSnippet(text, "привет.?")
	require.Empty(t, missing)
	_, empty := literalSnippet(text, "")
	require.Empty(t, empty)
	// Act and assert that the context shrinks relative to the result, not the original text.
	clipped, relative := literalSnippet(strings.Repeat("😀", 150)+text+strings.Repeat("界", 170), "привет.*")
	require.Equal(t, 250, utf8.RuneCountInString(clipped))
	require.Equal(t, 240, relative[0].Start)

	// Arrange cuts inside longer words around two mixed-script matches.
	word := "MatchПривет😀"
	middle := strings.Repeat("before ", 16) + "🧪 " + word + " / " + word + " " + strings.Repeat("after ", 14)
	passage := strings.Repeat("lead", 12) + " " + middle + strings.Repeat("pre-compaction", 8)
	// Act by building a marked excerpt from the middle of the passage.
	clipped, relative = literalSnippet(passage, "matchпривет😀")
	// Assert the cuts keep only complete words and the marker shifts the UTF-16 ranges.
	require.Equal(t, "…"+strings.TrimSpace(middle)+"…", clipped)
	require.Equal(t, []web.MatchRange{{Start: 116, End: 129}, {Start: 132, End: 145}}, relative)
	units := utf16.Encode([]rune(clipped))
	for _, match := range relative {
		require.Equal(t, word, string(utf16.Decode(units[match.Start:match.End])))
	}

	// Arrange a sentence boundary just before a long word and a second match ending at the period.
	ending := "😀 commits. " + strings.Repeat("before ", 15) + "commits."
	passage = ending + " " + strings.Repeat("pre-compaction", 20)
	// Act by matching once without the period, then with it.
	withoutPeriod, relative := literalSnippet(passage, "commits")
	withPeriod, punctuation := literalSnippet(passage, "commits.")
	// Assert trailing periods in source text are preserved verbatim before the ellipsis.
	require.Equal(t, ending+"…", withoutPeriod)
	require.Equal(t, []web.MatchRange{{Start: 3, End: 10}, {Start: 117, End: 124}}, relative)
	require.Equal(t, ending+"…", withPeriod)
	require.Equal(t, []web.MatchRange{{Start: 3, End: 11}, {Start: 117, End: 125}}, punctuation)
}

// TestSplitPassage checks preferred boundaries, overlap, hard rune limits and round-trip text.
func TestSplitPassage(t *testing.T) {
	t.Parallel()
	// Arrange a paragraph break near the target and a following unbroken Unicode passage.
	first := strings.Repeat("α", 1198) + "\n\n"
	source := first + strings.Repeat("😀", 2200)
	// Act by splitting the complete block.
	passages := splitPassage(source)
	// Assert the paragraph break is preferred and every next passage overlaps by exactly 160 runes.
	require.Greater(t, len(passages), 1)
	require.Equal(t, first, passages[0])
	rebuilt := passages[0]
	for _, next := range passages[1:] {
		runes := []rune(next)
		require.LessOrEqual(t, len(runes), 1600)
		require.True(t, utf8.ValidString(next))
		require.True(t, strings.HasSuffix(rebuilt, string(runes[:160])))
		rebuilt += string(runes[160:])
	}
	require.Equal(t, source, rebuilt)
	// Act and assert single newlines and spaces beat the hard split when no paragraph boundary exists.
	for _, delimiter := range []string{"\n", " "} {
		prefix := strings.Repeat("語", 1100) + delimiter
		require.Equal(t, prefix, splitPassage(prefix + strings.Repeat("語", 900))[0])
	}
	require.Empty(t, splitPassage(""))
}

// TestWorkflowHygieneKeepsAuthoredStructuredMetadata checks display fields remain searchable without coordinates.
func TestWorkflowHygieneKeepsAuthoredStructuredMetadata(t *testing.T) {
	t.Parallel()
	// Arrange structured workflow find and list results plus a long encoded fragment inside an identifier.
	binary := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("\x00\x01\x02\xfe\xf0", 90)))
	identifier := "prefix_" + binary + "_suffix"
	args := map[string]any{"run_id": "private argument", "cwd": "/work"}
	// Act by projecting recognized workflow operations and sanitizing the potentially ambiguous identifier.
	marker, find := toolContent(
		client.SubfleetServerKey,
		"workflow_find",
		"",
		args,
		`{"runs":[{"run_id":"private run","workflow_id":"flow","stage_id":"stage","description":"authored description"}]}`,
		"",
		subfleetmcp.Succeeded,
	)
	_, list := toolContent(
		client.SubfleetServerKey,
		"workflow_list",
		"",
		nil,
		`{"workflows":[{"id":"flow","description":"catalog description"}]}`,
		"",
		subfleetmcp.Succeeded,
	)
	actual := sanitize(identifier)
	// Assert authored fields survive while opaque IDs and the unrelated identifier are not rewritten.
	require.Contains(t, find, "authored description")
	require.Contains(t, list, "catalog description")
	require.NotContains(t, marker, "private")
	require.NotContains(t, find, "private")
	require.Equal(t, identifier, actual)
}

// TestHygiene strips recognized encodings and protocol tokens without corrupting ordinary JSON or identifiers.
func TestHygiene(t *testing.T) {
	t.Parallel()
	// Arrange inline payloads, explicit tokens, and unrelated third-party workflow JSON.
	ordinary := strings.Repeat("LongFunctionName", 48)
	code := "alpha+beta+2"
	thirdPartyJSON := `{"workflow_id":"build","run_id":"job7","revision":4}`
	text := strings.Join([]string{
		"data:image/png;charset=UTF-8;name=image.1;base64,AAAA==", ordinary,
		`{"orchestrator_token":"canary"}`, "auth sfo_example only",
		"data:image/png;base64,BBBB==\nImportant conclusion", "config_revision=123; git revision: abcdef",
		`{"revision":99,"config_revision":123}`,
		thirdPartyJSON,
		"data:image/png;base64,CCCC\r\n" + code + "\r\nNext",
		"data:image/png;base64,DDDD\nNext",
	}, "\n.\n")
	// Act by sanitizing unstructured prose, then by projecting a structured init call.
	clean := sanitize(text)
	marker, result := toolContent(
		client.SubfleetServerKey,
		"init",
		"",
		map[string]any{"orchestrator_token": "argument"},
		`{"orchestrator_token":"opaqueInit","unused":"not a displayed field"}`,
		"",
		subfleetmcp.Succeeded,
	)
	// Assert encodings, tokens, and raw init output are omitted while third-party JSON and identifiers stay intact.
	require.Equal(t, 4, strings.Count(clean, binaryOmitted))
	require.NotContains(t, clean, "data:image/png")
	require.Contains(t, clean, binaryOmitted+"\r\n"+code+"\r\nNext")
	require.Contains(t, clean, binaryOmitted+"\nNext")
	require.Contains(t, clean, thirdPartyJSON)
	require.Contains(t, clean, "Important conclusion")
	require.Contains(t, clean, "config_revision=123; git revision: abcdef")
	require.Contains(t, clean, `{"revision":99,"config_revision":123}`)
	require.Contains(t, clean, ordinary)
	require.NotContains(t, clean, "canary")
	require.NotContains(t, clean, "sfo_example")
	require.NotContains(t, marker, "argument")
	require.Empty(t, result)
}

// TestStructuredBinaryImageHygiene strips structured JSON media payloads without altering prose or code.
func TestStructuredBinaryImageHygiene(t *testing.T) {
	t.Parallel()
	// Arrange standalone, nested, multi-line, Anthropic, audio, argument, and prose samples.
	pngPayload := strings.Repeat("iVBORw0KGgoAAAANSUhEUg", 8)
	jpegPayload := strings.Repeat("/9j/4AAQSkZJRgABAQAAAQ", 8)
	standalone := `{"type":"image","data":"` + pngPayload + `","mimeType":"image/png"}`
	nested := `{"role":"toolResult","content":[{"type":"text","text":"PI_SUCCESS"},{"type":"image","data":"` +
		jpegPayload + `","mimeType":"image/jpeg"},{"type":"audio","data":"AUDIOBYTES","mimeType":"audio/wav"}]}`
	anthropic := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"CLAUDEBYTES"}}`
	multiline := "Captured screenshot successfully\n" + standalone + "\nDone"
	prose := `Discussion note: {"type":"image","data":"` + pngPayload + `"} should be ignored in prose.`
	args := map[string]any{
		"attachment": map[string]any{"type": "image", "data": pngPayload, "mimeType": "image/png"},
		"note":       "keep me\r\non another line",
		"empty":      "",
		"secret":     "sfo_test_canary",
	}

	// Act by sanitizing each structured payload, tool argument map, and prose string.
	cleanStandalone := sanitize(standalone)
	cleanNested := sanitize(nested)
	cleanAnthropic := sanitize(anthropic)
	cleanMultiline := sanitize(multiline)
	cleanProse := sanitize(prose)
	marker, _ := toolContent("tools", "screenshot", "", args, "", "", subfleetmcp.Succeeded)

	// Assert binary data fields are replaced with binaryOmitted while surrounding text and prose stay intact.
	for _, cleaned := range []string{cleanStandalone, cleanNested, cleanAnthropic, cleanMultiline, marker} {
		require.Contains(t, cleaned, binaryOmitted)
	}
	require.NotContains(t, cleanStandalone, pngPayload)
	require.Contains(t, cleanStandalone, `"mimeType":"image/png"`)
	require.NotContains(t, cleanNested, jpegPayload)
	require.NotContains(t, cleanNested, "AUDIOBYTES")
	require.Contains(t, cleanNested, "PI_SUCCESS")
	require.NotContains(t, cleanAnthropic, "CLAUDEBYTES")
	require.Contains(t, cleanMultiline, "Captured screenshot successfully")
	require.Contains(t, cleanMultiline, "\nDone")
	require.NotContains(t, cleanMultiline, pngPayload)
	require.NotContains(t, marker, pngPayload)
	require.Contains(t, marker, "\nempty: \"\"\nnote: keep me\non another line\nsecret: "+protocolOmitted)
	require.NotContains(t, marker, "sfo_test_canary")
	require.Equal(t, prose, cleanProse)

	// Act and assert bare base64, Unicode escapes, reversed key order, and exact 64-bit integer/format preservation.
	bareBase64 := `{"type":"base64","data":"BAREBASE64"}`
	escaped := `{"type":"im\u0061ge","data":"ESCAPEDBYTES"}`
	indented := "{\n  \"data\": \"REVERSED\",\n  \"id\": 9007199254740993,\n" +
		"  \"ratio\": 1.2500,\n  \"type\": \"image\"\n}"
	wantIndented := "{\n  \"data\": \"[binary omitted]\",\n  \"id\": 9007199254740993,\n" +
		"  \"ratio\": 1.2500,\n  \"type\": \"image\"\n}"
	require.JSONEq(t, `{"type":"base64","data":"[binary omitted]"}`, sanitize(bareBase64))
	require.JSONEq(t, `{"type":"image","data":"[binary omitted]"}`, sanitize(escaped))
	require.Equal(t, wantIndented, sanitize(indented))
	bareArgs := map[string]any{"blob": map[string]any{"type": "base64", "data": "ARGBASE64"}}
	bareMarker, _ := toolContent("tools", "upload", "", bareArgs, "", "", subfleetmcp.Succeeded)
	require.Contains(t, bareMarker, binaryOmitted)
	require.NotContains(t, bareMarker, "ARGBASE64")
}

// TestUnmatchedSnippetWordBoundary verifies continuation chunks drop partial leading words and prefix an ellipsis.
func TestUnmatchedSnippetWordBoundary(t *testing.T) {
	t.Parallel()
	// Arrange first-chunk prose and continuation chunks with Latin, Cyrillic, whitespace, and long unbroken prefixes.
	makeChunk := func(index int, text string) Chunk {
		return Chunk{
			ID:              1,
			ConversationKey: "orch-1",
			RootID:          "orch-1",
			ProjectKey:      "work",
			Turn:            1,
			Index:           index,
			AnchorCursor:    10,
			AnchorSlot:      0,
			Kind:            memory.BlockAssistant,
			CreatedAt:       time.Time{},
			Text:            text,
			ContentHash:     "",
		}
	}
	first := makeChunk(0, "Window truncation destroys prefix caching.")
	latinCont := makeChunk(1, "indow truncation destroys prefix caching.")
	cyrillicCont := makeChunk(2, "ой и светлой темах на 1280x800.")
	spaceCont := makeChunk(1, "   clean continuation boundary")
	unbrokenCont := makeChunk(1, "abcdefghijklmnopqrstuvwxyz0123456789 trailing")
	onlyFragment := makeChunk(1, "indow")
	longCont := makeChunk(1, "indow alpha beta gamma delta epsilon")

	// Act by formatting unmatched snippets for each chunk.
	gotFirst := unmatchedSnippet(&first, 240)
	gotLatin := unmatchedSnippet(&latinCont, 240)
	gotCyrillic := unmatchedSnippet(&cyrillicCont, 240)
	gotSpace := unmatchedSnippet(&spaceCont, 240)
	gotUnbroken := unmatchedSnippet(&unbrokenCont, 240)
	gotFragment := unmatchedSnippet(&onlyFragment, 240)
	gotLong := unmatchedSnippet(&longCont, 18)

	// Assert first chunks stay intact while continuation chunks align to a word start with a leading ellipsis.
	require.Equal(t, "Window truncation destroys prefix caching.", gotFirst)
	require.Equal(t, "…truncation destroys prefix caching.", gotLatin)
	require.Equal(t, "…и светлой темах на 1280x800.", gotCyrillic)
	require.Equal(t, "…clean continuation boundary", gotSpace)
	require.Equal(t, "…abcdefghijklmnopqrstuvwxyz0123456789 trailing", gotUnbroken)
	require.Equal(t, "…indow", gotFragment)
	require.Equal(t, "…alpha beta gamma…", gotLong)
}
