// Package theme defines watch color palettes, contrast adaptation, Markdown/syntax styling, and ANSI layout primitives.
package theme

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	markdownansi "charm.land/glamour/v2/ansi"
	glamourstyles "charm.land/glamour/v2/styles"
	"github.com/alecthomas/chroma/v2"
	chromastyles "github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

// Tone identifies a semantic foreground or surface in the monitor.
type Tone uint8

// Semantic foreground and background palette slots.
const (
	ToneText               Tone = iota // ToneText keeps role, task and transcript text readable.
	ToneMuted                          // ToneMuted identifies neutral metadata.
	ToneBorder                         // ToneBorder outlines a pane without focus.
	ToneDivider                        // ToneDivider separates fixed task details from the transcript.
	ToneAccent                         // ToneAccent identifies focus and active controls.
	ToneActivity                       // ToneActivity identifies running work and paused following.
	ToneSuccess                        // ToneSuccess identifies idle state, following, and successful tools.
	ToneFailure                        // ToneFailure identifies errors.
	ToneAssistant                      // ToneAssistant identifies assistant messages.
	ToneCanvas                         // ToneCanvas fills the panes and the space between them.
	ToneSummaryBackground              // ToneSummaryBackground separates the project summary.
	ToneFooterBackground               // ToneFooterBackground separates the navigation controls.
	ToneSelectedBackground             // ToneSelectedBackground marks the retained list selection.
	ToneFocusedBackground              // ToneFocusedBackground marks the selection while the list has focus.
	TonePromptBackground               // TonePromptBackground separates authored prompts.
	ToneAnswerBackground               // ToneAnswerBackground separates assistant output.
	ToneToolBackground                 // ToneToolBackground separates tool calls and results.
	toneCount                          // toneCount is the number of palette entries.
)

// Default uses the terminal's own ANSI palette.
const Default = "terminal"

// Error format and Chroma formatter names used when selecting a theme.
const (
	// unsupportedThemeFormat reports an unrecognized theme configuration value.
	unsupportedThemeFormat = "unsupported terminal_monitor.theme %q"
	// trueColorFormatter preserves the selected syntax colors.
	trueColorFormatter = "terminal16m"
	// ansiFormatter quantizes syntax to the terminal's own 16 slots.
	ansiFormatter = "terminal16"
)

// Theme holds the colors and Markdown style selected for one monitor launch.
type Theme struct {
	// colors stores the resolved ANSI color for each semantic Tone slot.
	colors [toneCount]ansi.Color
	// markdown holds the Glamour style configuration adapted to colors.
	markdown markdownansi.StyleConfig
	// formatter selects the Chroma ANSI formatter name for fenced code blocks.
	formatter string
	// codeColors caches RGB substitutions that raise low-contrast syntax tokens.
	codeColors *strings.Replacer
}

// Names returns all exact watch theme names in alphabetical order.
func Names() []string {
	names := append(chromastyles.Names(), Default)
	for name := range glamourstyles.DefaultStyles {
		if glamourScheme(name) != nil {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Select resolves the configured theme once from its exact name.
func Select(name string) (*Theme, error) {
	switch name {
	case Default:
		return terminalTheme(), nil
	default:
		if scheme, ok := chromastyles.Registry[name]; ok {
			return chromaTheme(name, scheme), nil
		}
		if scheme := glamourScheme(name); scheme != nil {
			return glamourTheme(name, *scheme), nil
		}
		return nil, fmt.Errorf(unsupportedThemeFormat, name)
	}
}

// glamourScheme selects a Glamour color scheme rather than an output mode.
func glamourScheme(name string) *markdownansi.StyleConfig {
	if name == glamourstyles.NoTTYStyle || name == glamourstyles.AsciiStyle {
		return nil
	}
	return glamourstyles.DefaultStyles[name]
}

// chromaTheme adapts the syntax scheme's canvas, body and accents to the monitor.
//
//nolint:misspell // Chroma spells its field Colour.
func chromaTheme(name string, scheme *chroma.Style) *Theme {
	text := scheme.Get(chroma.Text).Colour
	background := scheme.Get(chroma.Background).Background
	keyword, secondary := scheme.Get(chroma.Keyword).Colour, scheme.Get(chroma.NameFunction).Colour
	if !keyword.IsSet() || keyword == text {
		keyword = secondary
	}
	t := &Theme{
		colors: adaptPalette(
			chromaColor(background),
			chromaColor(text),
			chromaColor(keyword),
			chromaColor(secondary),
		),
		markdown:   markdownansi.StyleConfig{},
		formatter:  trueColorFormatter,
		codeColors: nil,
	}
	t.markdown = t.paletteMarkdown(name)
	t.codeColors = t.syntaxContrast(scheme)
	return t
}

// chromaColor returns nil for a slot the syntax preset leaves up to its reader.
//
//nolint:misspell // Chroma spells its type Colour.
func chromaColor(c chroma.Colour) ansi.Color {
	if !c.IsSet() {
		return nil
	}
	return ansi.RGBColor{R: c.Red(), G: c.Green(), B: c.Blue()}
}

// glamourTheme carries a Glamour color scheme into the monitor's chrome.
func glamourTheme(name string, style markdownansi.StyleConfig) *Theme {
	bg := style.Code.BackgroundColor
	if style.CodeBlock.Chroma != nil && style.CodeBlock.Chroma.Background.BackgroundColor != nil {
		bg = style.CodeBlock.Chroma.Background.BackgroundColor
	}
	if name == glamourstyles.LightStyle {
		// The light preset's fenced-code background does not describe its document canvas.
		bg = nil
	}
	t := &Theme{
		colors: adaptPalette(glamourColor(bg), glamourColor(style.Document.Color),
			glamourColor(style.Link.Color), glamourColor(style.Heading.Color)),
		markdown:   style,
		formatter:  trueColorFormatter,
		codeColors: nil,
	}
	if name == glamourstyles.LightStyle {
		t.correctLightMarkdown()
	} else if syntax := style.CodeBlock.Chroma; syntax != nil {
		t.codeColors = t.codeContrast([]ansi.Color{
			glamourColor(
				syntax.Text.Color,
			),
			glamourColor(syntax.Comment.Color),
			glamourColor(syntax.CommentPreproc.Color),
		})
	}
	// Use the resolved readable body foreground even if the preset leaves it unset.
	t.markdown.Document.Color = markdownColor(t.colors[ToneText])
	if style.CodeBlock.Chroma == nil && style.CodeBlock.Theme == "" {
		t.markdown.CodeBlock.Color = markdownColor(t.colors[ToneAssistant])
	}
	return t
}

// glamourColor reads either the hex color or the indexed color used by a Glamour preset.
func glamourColor(value *string) ansi.Color {
	if value == nil {
		return nil
	}
	if i, err := strconv.ParseUint(*value, 10, 8); err == nil {
		return ansi.IndexedColor(i)
	}
	return ansi.XParseColor(*value)
}

// terminalTheme uses the terminal's own ANSI slots, without injecting named RGB colors.
func terminalTheme() *Theme {
	t := &Theme{
		colors: [toneCount]ansi.Color{
			ToneText:               ansi.BrightWhite,
			ToneMuted:              ansi.White,
			ToneBorder:             ansi.White,
			ToneDivider:            ansi.BrightBlack,
			ToneAccent:             ansi.BrightCyan,
			ToneActivity:           ansi.BrightYellow,
			ToneSuccess:            ansi.BrightGreen,
			ToneFailure:            ansi.BrightRed,
			ToneAssistant:          ansi.BrightMagenta,
			ToneCanvas:             ansi.Black,
			ToneSummaryBackground:  ansi.Blue,
			ToneFooterBackground:   ansi.Black,
			ToneSelectedBackground: ansi.BrightBlack,
			ToneFocusedBackground:  ansi.Blue,
			TonePromptBackground:   ansi.Blue,
			ToneAnswerBackground:   ansi.BrightBlack,
			ToneToolBackground:     ansi.BrightBlack,
		},
		markdown:   markdownansi.StyleConfig{},
		formatter:  ansiFormatter,
		codeColors: nil,
	}
	t.markdown = t.paletteMarkdown("")
	t.markdown.CodeBlock.Chroma = terminalSyntax()
	return t
}
