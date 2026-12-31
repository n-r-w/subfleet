//go:build !integration

package chattitle

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/settings"
)

// TestNamespaceSpecDefaultsAndOverrides checks chat.title defaults and per-project override rules.
func TestNamespaceSpecDefaultsAndOverrides(t *testing.T) {
	t.Parallel()
	// Arrange the registered namespace specification.
	spec := NamespaceSpec()

	// Act by resolving default global settings and validating project-scope patches.
	resolved := settings.ResolveNamespace(spec, settings.ScopeGlobal, mo.None[string](), nil, nil)
	decoded := DecodeSettings(resolved)
	projectValidErrs := settings.ValidatePatch(spec, settings.ScopeProject, settings.Patch{
		Values: map[string]settings.Value{FieldInstructions: settings.StringValue("Use imperative mood")},
		Reset:  nil,
	})
	projectForbiddenErrs := settings.ValidatePatch(spec, settings.ScopeProject, settings.Patch{
		Values: map[string]settings.Value{
			FieldEnabled:  settings.BoolValue(true),
			FieldBackend:  settings.StringValue("pi"),
			FieldModel:    settings.StringValue("fast"),
			FieldThinking: settings.StringValue("low"),
		},
		Reset: nil,
	})

	// Assert enabled defaults to false, instructions allows project overrides, and global-only fields reject them.
	require.Equal(t, Namespace, spec.Namespace)
	require.False(t, decoded.Enabled)
	require.Empty(t, decoded.Backend)
	require.Empty(t, decoded.Model)
	require.Empty(t, decoded.Thinking)
	require.Equal(t, DefaultInstructions, decoded.Instructions)
	require.Empty(t, projectValidErrs)
	require.Len(t, projectForbiddenErrs, 4)
}

// TestPromptTemplateMatchesBuildSystemPrompt checks exact character equivalence between builder and template.
func TestPromptTemplateMatchesBuildSystemPrompt(t *testing.T) {
	t.Parallel()
	// Arrange the single-source prompt template and test cases covering named projects, custom and empty instructions.
	tpl := PromptTemplate()
	require.Equal(t, ProjectPlaceholder, tpl.ProjectPlaceholder)
	require.Contains(t, tpl.BeforeInstructions, ProjectPlaceholder)
	require.Contains(t, tpl.EmptyInstructionsPrompt, ProjectPlaceholder)

	renderFromTemplate := func(projectName, instructions string) string {
		trimmed := strings.TrimSpace(instructions)
		if trimmed == "" {
			return strings.ReplaceAll(tpl.EmptyInstructionsPrompt, tpl.ProjectPlaceholder, projectName)
		}
		return strings.ReplaceAll(tpl.BeforeInstructions, tpl.ProjectPlaceholder, projectName) +
			trimmed +
			strings.ReplaceAll(tpl.AfterInstructions, tpl.ProjectPlaceholder, projectName)
	}

	// Act and assert exact character-for-character equality for custom and empty instructions with a project name.
	require.Equal(
		t,
		BuildSystemPrompt("Subfleet", "  Prefer short noun phrases.  "),
		renderFromTemplate("Subfleet", "  Prefer short noun phrases.  "),
	)
	require.Equal(
		t,
		BuildSystemPrompt("Subfleet", "   \n\t  "),
		renderFromTemplate("Subfleet", "   \n\t  "),
	)
	require.NotContains(t, BuildSystemPrompt("Subfleet", ""), "\n---\n")

	// Act and assert generic project-omission line when project name is empty.
	unnamed := BuildSystemPrompt("", DefaultInstructions)
	require.NotContains(t, unnamed, ProjectPlaceholder)
	require.Contains(t, unnamed, "<first_user_prompt>")
	require.Contains(t, unnamed, DefaultInstructions)

	// Act and assert project names with repeated whitespace, quotes, and backslashes escape consistently.
	quotedName := `Demo   "API" \ core`
	escapedQuoted := `Demo \"API\" \\ core`
	require.Equal(
		t,
		BuildSystemPrompt(quotedName, "Keep it brief."),
		renderFromTemplate(escapedQuoted, "Keep it brief."),
	)
}

// TestWrapFirstPrompt checks explicit data delimiter wrapping.
func TestWrapFirstPrompt(t *testing.T) {
	t.Parallel()
	// Act by wrapping prepared prompt text.
	got := WrapFirstPrompt("Fix login retry loop")

	// Assert prompt text is delimited inside <first_user_prompt> tags.
	require.Equal(t, "<first_user_prompt>\nFix login retry loop\n</first_user_prompt>", got)
}

// TestPreparePrompt checks skipping unusable prompts, image suffixes, and head+tail truncation within 8000 runes.
func TestPreparePrompt(t *testing.T) {
	t.Parallel()
	// Act and assert image-only and blank prompts skip generation.
	_, ok := PreparePrompt("   \n\t ", "   \n\t ", false, 2)
	require.False(t, ok)

	// Act and assert prompts that collapse to empty after placeholder stripping skip generation.
	_, ok = PreparePrompt("[redacted]  \n [redacted]", "  \n ", true, 0)
	require.False(t, ok)

	// Act and assert redacted token-only JSON envelopes skip generation while real text or raw punctuation runs.
	_, ok = PreparePrompt(`{[redacted]}`, `{}`, true, 0)
	require.False(t, ok)

	withQuestion, ok := PreparePrompt(
		"{[redacted]}\nWhy did auth fail?",
		"{}\nWhy did auth fail?",
		true,
		0,
	)
	require.True(t, ok)
	require.Contains(t, withQuestion, "Why did auth fail?")

	punctOnly, ok := PreparePrompt("{}", "{}", false, 0)
	require.True(t, ok)
	require.Equal(t, "{}", punctOnly)

	// Act and assert Markdown emphasis or inline-code wrappers around redacted tokens skip,
	// while wrapped tokens accompanying prose or unredacted Markdown punctuation remain usable.
	_, ok = PreparePrompt("_[redacted]_", "__", true, 0)
	require.False(t, ok)
	_, ok = PreparePrompt("`[redacted]`", "``", true, 0)
	require.False(t, ok)
	_, ok = PreparePrompt("**[redacted]**", "****", true, 0)
	require.False(t, ok)

	wrappedWithQuestion, ok := PreparePrompt(
		"`[redacted]` Why did auth fail?",
		"`` Why did auth fail?",
		true,
		0,
	)
	require.True(t, ok)
	require.Equal(t, "`[redacted]` Why did auth fail?", wrappedWithQuestion)

	unredactedMarkdown, ok := PreparePrompt("**", "**", false, 0)
	require.True(t, ok)
	require.Equal(t, "**", unredactedMarkdown)

	// Act and assert CRLF normalization and singular/plural image markers.
	single, ok := PreparePrompt("line1\r\nline2\r\n", "line1\r\nline2\r\n", false, 1)
	require.True(t, ok)
	require.Equal(t, "line1\nline2\n\n[image attached]", single)

	plural, ok := PreparePrompt("check chart", "check chart", false, 3)
	require.True(t, ok)
	require.Equal(t, "check chart\n\n[3 images attached]", plural)

	// Arrange an oversized prompt with distinct head and tail words and attached images.
	headWords := strings.Repeat("alpha ", 1000)
	middleWords := strings.Repeat("middle ", 1000)
	tailWords := strings.Repeat("omega ", 1000)
	oversized := headWords + middleWords + tailWords

	// Act by preparing oversized prompts both without and with images.
	boundedPlain, ok := PreparePrompt(oversized, oversized, false, 0)
	require.True(t, ok)
	boundedWithImages, ok := PreparePrompt(oversized, oversized, false, 12)
	require.True(t, ok)

	// Assert both outputs stay within MaxInputRunes, include the truncation marker, and retain head and tail context.
	require.LessOrEqual(t, utf8.RuneCountInString(boundedPlain), MaxInputRunes)
	require.Contains(t, boundedPlain, TruncationMarker)
	require.True(t, strings.HasPrefix(boundedPlain, "alpha "))
	require.True(t, strings.HasSuffix(boundedPlain, "omega"))

	require.LessOrEqual(t, utf8.RuneCountInString(boundedWithImages), MaxInputRunes)
	require.Contains(t, boundedWithImages, TruncationMarker)
	require.True(t, strings.HasSuffix(boundedWithImages, "\n\n[12 images attached]"))
}

// TestNormalizeTitle checks output cleanup, wrapper stripping, placeholder rejection, and 80-rune truncation.
func TestNormalizeTitle(t *testing.T) {
	t.Parallel()
	// Arrange representative malformed model outputs and expected normalized single-line titles.
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "plain title with trailing punctuation",
			raw:  "Fix SQLite lock contention.",
			want: "Fix SQLite lock contention",
		},
		{
			name: "reasoning block fence and markdown heading",
			raw:  "<think>internal</think>\n```markdown\n## Title: **Refactor `auth` retry loop**:\nSecond line\n```",
			want: "Refactor `auth` retry loop",
		},
		{
			name: "json title object with quotes and unicode line separator",
			raw:  "{\"title\": \"\\u201cChat Title: Fix SSE reconnect\\u201d\\u2028extra\"}",
			want: "Fix SSE reconnect",
		},
		{
			name: "bullet prefix and guillemets with collapsed spaces",
			raw:  "\n\n- «Subject:   Add   dark\tmode   toggle  »;",
			want: "Add dark mode toggle",
		},
		{
			name: "preserves internal quotes",
			raw:  "'alpha' and 'beta'",
			want: "'alpha' and 'beta'",
		},
		{
			name: "placeholder echo rejected",
			raw:  "  \"New Chat\"  ",
			want: "",
		},
		{
			name: "untitled placeholder rejected",
			raw:  "Title: Untitled.",
			want: "",
		},
		{
			name: "chat title placeholder rejected",
			raw:  "**Chat Title**",
			want: "",
		},
		{
			name: "exactly 80 runes kept intact",
			raw:  strings.Repeat("a", MaxTitleRunes),
			want: strings.Repeat("a", MaxTitleRunes),
		},
		{
			name: "single asterisk emphasized placeholder rejected",
			raw:  "*Untitled*",
			want: "",
		},
		{
			name: "single underscore emphasized placeholder rejected",
			raw:  "_Untitled_",
			want: "",
		},
		{
			name: "bold markdown label prefix stripped",
			raw:  "**Title:** Fix cache.",
			want: "Fix cache",
		},
		{
			name: "italic markdown label prefix stripped",
			raw:  "*Title:* Fix cache.",
			want: "Fix cache",
		},
		{
			name: "underscore bold chat title label prefix stripped",
			raw:  "__Chat title:__ Fix cache",
			want: "Fix cache",
		},
		{
			name: "heading label and single emphasis stripped",
			raw:  "## Title: *Cache*.",
			want: "Cache",
		},
		{
			name: "label with empty quoted string rejected",
			raw:  `Title: ""`,
			want: "",
		},
		{
			name: "empty emphasis pairs rejected",
			raw:  "**",
			want: "",
		},
		{
			name: "json object with null title rejected",
			raw:  `{"title":null}`,
			want: "",
		},
		{
			name: "json object with numeric title rejected",
			raw:  `{"title":42}`,
			want: "",
		},
		{
			name: "unclosed leading think tag rejected",
			raw:  "<think>private thoughts",
			want: "",
		},
		{
			name: "unclosed leading unicode think tag rejected",
			raw:  "◁think▷private thoughts",
			want: "",
		},
		{
			name: "adjacent empty fenced block rejected",
			raw:  "```\n```",
			want: "",
		},
		{
			name: "adjacent empty fenced block with language label rejected",
			raw:  "```text\n```",
			want: "",
		},
		{
			name: "populated fenced title with language label preserved",
			raw:  "```text\nFix cache race\n```",
			want: "Fix cache race",
		},
		{
			name: "nested reasoning and double fence unwrapped inside NormalizeTitle",
			raw:  "<think>plan</think>\n```markdown\n<think>refine</think>\n```text\nFix nested fence\n```\n```",
			want: "Fix nested fence",
		},
	}

	for _, tc := range cases {
		// Act and assert each normalization case.
		require.Equal(t, tc.want, NormalizeTitle(tc.raw), tc.name)
	}

	// Act on a >80-rune sentence, a short prefix plus overlong identifier, and an unbroken >80-rune Unicode token.
	longSentence := "Investigate flaky background worker cancellation during daemon shutdown under heavy load"
	truncatedSentence := NormalizeTitle(longSentence)
	shortPrefixLongID := "Fix " + strings.Repeat("x", 90)
	truncatedShortPrefix := NormalizeTitle(shortPrefixLongID)
	longToken := strings.Repeat("я", 95)
	truncatedToken := NormalizeTitle(longToken)

	// Assert all are capped at 80 runes with ellipsis, backing up to the last available whitespace before hard cutting.
	require.LessOrEqual(t, utf8.RuneCountInString(truncatedSentence), MaxTitleRunes)
	require.True(t, strings.HasSuffix(truncatedSentence, "…"))
	require.Equal(
		t,
		"Investigate flaky background worker cancellation during daemon shutdown under…",
		truncatedSentence,
	)

	require.Equal(t, "Fix…", truncatedShortPrefix)

	require.Equal(t, MaxTitleRunes, utf8.RuneCountInString(truncatedToken))
	require.Equal(t, strings.Repeat("я", MaxTitleRunes-1)+"…", truncatedToken)
}
