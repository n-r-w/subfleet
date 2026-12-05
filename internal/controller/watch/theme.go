package watch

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

// tone identifies a semantic foreground or surface in the monitor.
type tone uint8

const (
	textTone           tone = iota // textTone keeps role, task and transcript text readable.
	muted                          // muted identifies neutral metadata.
	border                         // border outlines a pane without focus.
	divider                        // divider separates fixed task details from the transcript.
	accent                         // accent identifies focus and active controls.
	activity                       // activity identifies running work and paused following.
	success                        // success identifies idle state, following, and successful tools.
	failure                        // failure identifies errors.
	assistant                      // assistant identifies assistant messages.
	canvas                         // canvas fills the panes and the space between them.
	summaryBackground              // summaryBackground separates the project summary.
	footerBackground               // footerBackground separates the navigation controls.
	selectedBackground             // selectedBackground marks the retained list selection.
	focusedBackground              // focusedBackground marks the selection while the list has focus.
	promptBackground               // promptBackground separates authored prompts.
	answerBackground               // answerBackground separates assistant output.
	toolBackground                 // toolBackground separates tool calls and results.
	toneCount                      // toneCount is the number of palette entries.
)

// DefaultTheme uses the terminal's own ANSI palette.
const DefaultTheme = "terminal"

const (
	trueColorFormatter = "terminal16m" // trueColorFormatter preserves the selected syntax colors.
	ansiFormatter      = "terminal16"  // ansiFormatter quantizes syntax to the terminal's own 16 slots.
)

// Theme holds the colors and Markdown style selected for one monitor launch.
type Theme struct {
	colors     [toneCount]ansi.Color
	markdown   markdownansi.StyleConfig
	formatter  string
	codeColors *strings.Replacer
}

// ThemeNames returns all exact watch theme names in alphabetical order.
func ThemeNames() []string {
	names := append(chromastyles.Names(), DefaultTheme)
	for name := range glamourstyles.DefaultStyles {
		if glamourScheme(name) != nil {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// SelectTheme resolves the configured theme once from its exact name.
func SelectTheme(name string) (*Theme, error) {
	switch name {
	case DefaultTheme:
		return terminalTheme(), nil
	default:
		if scheme, ok := chromastyles.Registry[name]; ok {
			return chromaTheme(name, scheme), nil
		}
		if scheme := glamourScheme(name); scheme != nil {
			return glamourTheme(name, *scheme), nil
		}
		return nil, fmt.Errorf("unsupported watch.theme %q", name)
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
	t.markdown.Document.Color = markdownColor(t.colors[textTone])
	if style.CodeBlock.Chroma == nil && style.CodeBlock.Theme == "" {
		t.markdown.CodeBlock.Color = markdownColor(t.colors[assistant])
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
			textTone:           ansi.BrightWhite,
			muted:              ansi.White,
			border:             ansi.White,
			divider:            ansi.BrightBlack,
			accent:             ansi.BrightCyan,
			activity:           ansi.BrightYellow,
			success:            ansi.BrightGreen,
			failure:            ansi.BrightRed,
			assistant:          ansi.BrightMagenta,
			canvas:             ansi.Black,
			summaryBackground:  ansi.Blue,
			footerBackground:   ansi.Black,
			selectedBackground: ansi.BrightBlack,
			focusedBackground:  ansi.Blue,
			promptBackground:   ansi.Blue,
			answerBackground:   ansi.BrightBlack,
			toolBackground:     ansi.BrightBlack,
		},
		markdown:   markdownansi.StyleConfig{},
		formatter:  ansiFormatter,
		codeColors: nil,
	}
	t.markdown = t.paletteMarkdown("")
	t.markdown.CodeBlock.Chroma = terminalSyntax()
	return t
}
