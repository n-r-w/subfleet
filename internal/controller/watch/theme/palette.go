package theme

import (
	"image/color"
	"math"

	"github.com/charmbracelet/x/ansi"
)

// adaptPalette derives monitor surfaces and readable foregrounds from one source scheme.
func adaptPalette(background, text, focus, answer ansi.Color) [toneCount]ansi.Color {
	base := canvasColor(background, text)
	white := asRGB(ansi.BrightWhite)
	black := asRGB(ansi.Black)
	ink := black
	if contrast(white, base) > contrast(black, base) {
		ink = white
	}

	const (
		bodyContrast, detailContrast          = 4.5, 3.0
		metadataDepth, borderDepth, ruleDepth = 0.68, 0.37, 0.16
		focusedDepth, selectedDepth           = 0.18, 0.12
		summaryDepth, footerDepth             = 0.14, 0.07
		promptDepth, answerDepth, toolDepth   = 0.13, 0.09, 0.06
	)
	selected := mix(base, ink, focusedDepth)
	body := readable(asRGBOr(text, ink), selected, ink, bodyContrast)
	primary := readable(asRGBOr(focus, body), selected, ink, detailContrast)
	secondary := readable(asRGBOr(answer, primary), selected, ink, detailContrast)
	working, good, bad := statusSeeds(body, primary, secondary)

	return [toneCount]ansi.Color{
		ToneText:               body,
		ToneMuted:              readable(mix(base, body, metadataDepth), selected, ink, detailContrast),
		ToneBorder:             mix(base, ink, borderDepth),
		ToneDivider:            mix(base, ink, ruleDepth),
		ToneAccent:             primary,
		ToneActivity:           readable(working, selected, ink, detailContrast),
		ToneSuccess:            readable(good, selected, ink, detailContrast),
		ToneFailure:            readable(bad, selected, ink, detailContrast),
		ToneAssistant:          secondary,
		ToneCanvas:             base,
		ToneSummaryBackground:  mix(base, ink, summaryDepth),
		ToneFooterBackground:   mix(base, ink, footerDepth),
		ToneSelectedBackground: mix(base, ink, selectedDepth),
		ToneFocusedBackground:  selected,
		TonePromptBackground:   mix(base, ink, promptDepth),
		ToneAnswerBackground:   mix(base, ink, answerDepth),
		ToneToolBackground:     mix(base, ink, toolDepth),
	}
}

// canvasColor supplies a neutral background for styles that do not specify a canvas.
func canvasColor(background, text ansi.Color) ansi.RGBColor {
	if background != nil {
		return asRGB(background)
	}
	const lightInk = 0.35
	if text != nil && luminance(text) > lightInk {
		return asRGB(ansi.Black)
	}
	return asRGB(ansi.BrightWhite)
}

// statusSeeds keeps monochrome schemes neutral and preserves status hues in color schemes.
func statusSeeds(text, primary, secondary ansi.RGBColor) (working, good, bad ansi.RGBColor) {
	if !hasHue(text) && !hasHue(primary) && !hasHue(secondary) {
		return text, text, text
	}
	const themeWeight = 0.15
	return mix(asRGB(ansi.Yellow), text, themeWeight),
		mix(asRGB(ansi.Green), text, themeWeight), mix(asRGB(ansi.Red), text, themeWeight)
}

// hasHue distinguishes an actual color accent from subtle variation in gray text.
func hasHue(c ansi.RGBColor) bool {
	const minSpread = 20
	return max(c.R, c.G, c.B)-min(c.R, c.G, c.B) >= minSpread
}

// readable moves a low-contrast swatch toward neutral ink without replacing a readable source color.
func readable(c, background, ink ansi.RGBColor, minimum float64) ansi.RGBColor {
	const steps = 8
	for step := range steps {
		candidate := mix(c, ink, float64(step)/steps)
		if contrast(candidate, background) >= minimum {
			return candidate
		}
	}
	return ink
}

// mix interpolates ANSI RGB channels to produce related surface tones.
func mix(from, to ansi.RGBColor, amount float64) ansi.RGBColor {
	channel := func(start, end uint8) uint8 {
		return uint8(math.Round((1-amount)*float64(start) + amount*float64(end)))
	}
	return ansi.RGBColor{R: channel(from.R, to.R), G: channel(from.G, to.G), B: channel(from.B, to.B)}
}

// asRGBOr uses fallback when a source scheme does not define the requested slot.
func asRGBOr(c ansi.Color, fallback ansi.RGBColor) ansi.RGBColor {
	if c == nil {
		return fallback
	}
	return asRGB(c)
}

// asRGB reads the upper eight bits of the standard color.Color channels.
//
//nolint:gosec // RGBA returns 16-bit channel values.
func asRGB(c ansi.Color) ansi.RGBColor {
	r, g, b, _ := c.RGBA()
	const lowByte = 8
	return ansi.RGBColor{
		R: uint8(r >> lowByte),
		G: uint8(g >> lowByte),
		B: uint8(b >> lowByte),
	}
}

// contrast measures the relative difference in luminance between two colors.
func contrast(a, b color.Color) float64 {
	const offset = 0.05
	l, r := luminance(a), luminance(b)
	return (max(l, r) + offset) / (min(l, r) + offset)
}

// luminance gives the relative luminance of an sRGB color.
func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	const redWeight, greenWeight, blueWeight = 0.2126, 0.7152, 0.0722
	return redWeight*linearChannel(r) + greenWeight*linearChannel(g) + blueWeight*linearChannel(b)
}

// linearChannel removes the sRGB transfer curve from a color.Color channel.
func linearChannel(c uint32) float64 {
	const channelMax, darkThreshold = 0xffff, 0.04045
	const lowSlope, curveOffset, curveScale, exponent = 12.92, 0.055, 1.055, 2.4
	v := float64(c) / channelMax
	if v <= darkThreshold {
		return v / lowSlope
	}
	return math.Pow((v+curveOffset)/curveScale, exponent)
}
