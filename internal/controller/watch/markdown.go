package watch

import (
	"fmt"
	"strconv"

	"charm.land/glamour/v2"
	markdownansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

// makeMarkdown creates a width-specific formatter with no terminal hyperlinks or remote images.
func (p *Theme) makeMarkdown(width int) *glamour.TermRenderer {
	style := p.markdown
	style.Document.BlockPrefix, style.Document.BlockSuffix = "", ""
	style.Document.Margin = new(uint(1))
	style.H1.Prefix, style.H1.Suffix = " ", " "
	style.H2.Prefix, style.H3.Prefix, style.H4.Prefix, style.H5.Prefix, style.H6.Prefix = "", "", "", "", ""
	// The fixed style and numeric width cannot fail to decode; a plain rendering remains available.
	renderer, _ := glamour.NewTermRenderer(
		glamour.WithStyles(style), glamour.WithWordWrap(width), glamour.WithChromaFormatter(p.formatter),
	)
	return renderer
}

// paletteMarkdown maps Markdown prose to the chrome palette and uses the selected syntax scheme for code blocks.
func (p *Theme) paletteMarkdown(syntax string) markdownansi.StyleConfig {
	style := styles.DarkStyleConfig
	text := markdownColor(p.colors[textTone])
	focus := markdownColor(p.colors[accent])
	style.Document.Color = text
	style.Heading.Color = focus
	style.H1.Color, style.H1.BackgroundColor = focus, nil
	style.H6.Color = focus
	style.HorizontalRule.Color = markdownColor(p.colors[divider])
	style.Link.Color, style.LinkText.Color = focus, focus
	style.Image.Color, style.ImageText.Color = focus, markdownColor(p.colors[muted])
	style.Code.Color, style.Code.BackgroundColor = markdownColor(p.colors[assistant]), nil
	style.CodeBlock.Color = text
	style.CodeBlock.Chroma, style.CodeBlock.Theme = nil, syntax
	return style
}

// terminalSyntax uses bright native foregrounds on both cards without setting a code background.
func terminalSyntax() *markdownansi.Chroma {
	keyword := terminalSyntaxInk(ansi.BrightCyan)
	keyword.Bold = new(true)
	comment := terminalSyntaxInk(ansi.BrightWhite)
	comment.Italic = new(true)
	//nolint:exhaustruct_v5 // Unlisted token classes intentionally inherit the readable text foreground.
	return &markdownansi.Chroma{
		Text:          terminalSyntaxInk(ansi.BrightWhite),
		Comment:       comment,
		Keyword:       keyword,
		NameBuiltin:   terminalSyntaxInk(ansi.BrightWhite),
		LiteralNumber: terminalSyntaxInk(ansi.BrightYellow),
		LiteralString: terminalSyntaxInk(ansi.BrightYellow),
	}
}

// terminalSyntaxInk gives Chroma the RGB input it maps to the requested slot with its ANSI16 formatter.
func terminalSyntaxInk(slot ansi.BasicColor) markdownansi.StylePrimitive {
	//nolint:exhaustruct_v5 // This style sets only the token foreground.
	return markdownansi.StylePrimitive{Color: markdownColor(asRGB(slot))}
}

// correctLightMarkdown adjusts the light preset's inherited headings and fenced syntax for both card surfaces.
func (p *Theme) correctLightMarkdown() {
	const headingContrast, syntaxContrast = 4.5, 3.0
	p.ensureLightForeground(&p.markdown.Heading.StylePrimitive, headingContrast)
	if p.markdown.CodeBlock.Chroma == nil {
		return
	}
	// The bundled preset is shared. Only change the syntax copy owned by this launch.
	syntax := *p.markdown.CodeBlock.Chroma
	for _, rule := range []*markdownansi.StylePrimitive{
		&syntax.Text, &syntax.Comment, &syntax.CommentPreproc,
		&syntax.Keyword, &syntax.KeywordReserved, &syntax.KeywordNamespace, &syntax.KeywordType,
		&syntax.Operator, &syntax.Punctuation, &syntax.NameBuiltin, &syntax.NameTag,
		&syntax.NameAttribute, &syntax.NameClass, &syntax.NameConstant, &syntax.NameDecorator, &syntax.NameFunction,
		&syntax.LiteralNumber, &syntax.LiteralString, &syntax.LiteralStringEscape,
		&syntax.GenericDeleted, &syntax.GenericInserted, &syntax.GenericSubheading,
	} {
		p.ensureLightForeground(rule, syntaxContrast)
	}
	p.markdown.CodeBlock.Chroma = &syntax
}

// ensureLightForeground retains readable swatches and those paired with their own background.
func (p *Theme) ensureLightForeground(rule *markdownansi.StylePrimitive, minimum float64) {
	original := glamourColor(rule.Color)
	if original == nil || rule.BackgroundColor != nil {
		return
	}
	enough := func(ink ansi.Color) bool {
		for _, surface := range []tone{promptBackground, answerBackground} {
			bg := p.colors[surface]
			if contrast(ink, bg) < minimum || contrast(ansi.Convert256(ink), ansi.Convert256(bg)) < minimum {
				return false
			}
		}
		return true
	}
	if enough(original) {
		return
	}
	from, ink := asRGB(original), asRGB(p.colors[textTone])
	const steps = 8
	for step := 1; step < steps; step++ {
		candidate := mix(from, ink, float64(step)/steps)
		if enough(candidate) {
			rule.Color = markdownColor(candidate)
			return
		}
	}
	rule.Color = markdownColor(ink)
}

// markdownColor retains terminal palette indices when sending a color to Glamour.
func markdownColor(c ansi.Color) *string {
	if slot, ok := c.(ansi.BasicColor); ok {
		return new(strconv.Itoa(int(slot)))
	}
	rgb := asRGB(c)
	const hex = "#%02x%02x%02x"
	return new(fmt.Sprintf(hex, rgb.R, rgb.G, rgb.B))
}
