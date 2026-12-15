package theme

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/charmbracelet/x/ansi"
)

// syntaxContrast maps low-contrast preset foregrounds to readable shades on the monitor's cards.
//
//nolint:misspell // Chroma spells its field Colour.
func (p *Theme) syntaxContrast(scheme *chroma.Style) *strings.Replacer {
	background := scheme.Get(chroma.Background).Background
	protected := make(map[ansi.RGBColor]bool)
	for _, token := range scheme.Types() {
		entry := scheme.Get(token)
		if c := chromaColor(entry.Colour); c != nil {
			rgb := asRGB(c)
			// Leave foregrounds paired with an explicit token background as authored.
			protected[rgb] = protected[rgb] || (entry.Background.IsSet() && entry.Background != background)
		}
	}
	colors := make([]ansi.Color, 0, len(protected))
	for color, keep := range protected {
		if !keep {
			colors = append(colors, color)
		}
	}
	return p.codeContrast(colors)
}

// codeContrast prepares RGB substitutions once instead of looking up palettes while rendering history.
func (p *Theme) codeContrast(colors []ansi.Color) *strings.Replacer {
	const syntaxContrast = 3.0
	background := asRGB(p.colors[TonePromptBackground])
	ink := asRGB(p.colors[ToneText])
	var pairs []string
	for _, color := range colors {
		if color == nil {
			continue
		}
		original := asRGB(color)
		adjusted := readable(original, background, ink, syntaxContrast)
		if original != adjusted {
			pairs = append(pairs, ansi.NewStyle().ForegroundColor(original).String(),
				ansi.NewStyle().ForegroundColor(adjusted).String())
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}
