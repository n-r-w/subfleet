//go:build integration

package watch

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// CellColors holds the terminal colors set at a visible cell.
type CellColors struct {
	// Foreground is the normalized foreground color token (default, ansi:N, or #rrggbb).
	Foreground string
	// Background is the normalized background color token (default, ansi:N, or #rrggbb).
	Background string
}

// ColorsAt reports the terminal colors at the first cell of a visible marker.
func ColorsAt(frame, marker string) CellColors {
	offset := strings.Index(ansi.Strip(frame), marker)
	if offset < 0 {
		return CellColors{
			Foreground: "missing",
			Background: "missing",
		}
	}
	return styleAt(frame, offset).colors()
}

// ContrastAt reads the foreground and background at a byte offset in the plain frame.
func ContrastAt(frame string, offset int) (float64, CellColors) {
	style := styleAt(frame, offset)
	if style.fg == nil || style.bg == nil {
		return 0, style.colors()
	}
	const offsetLuminance = 0.05
	fg, bg := luminance(style.fg), luminance(style.bg)
	return (max(fg, bg) + offsetLuminance) / (min(fg, bg) + offsetLuminance), style.colors()
}

// luminance computes the relative luminance of the RGB represented by a captured terminal color.
func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	linear := func(channel uint32) float64 {
		v := float64(channel) / 65535
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// styleAt reports the terminal attributes in effect at a byte offset in the plain frame.
func styleAt(frame string, offset int) cellStyle {
	parser := ansi.NewParser()
	var state byte
	var colors cellStyle
	for len(frame) > 0 {
		seq, _, n, next := ansi.DecodeSequence(frame, state, parser)
		frame, state = frame[n:], next
		const csi, sgr = "\x1b[", "m"
		if strings.HasPrefix(seq, csi) && strings.HasSuffix(seq, sgr) {
			colors.apply(parser.Params())
		} else if ansi.Strip(seq) != "" {
			if offset == 0 {
				break
			}
			offset -= len(seq)
		}
	}
	return colors
}

// colors describes the color attributes that matter to frame assertions.
func (s cellStyle) colors() CellColors {
	return CellColors{
		Foreground: describeColor(s.fg),
		Background: describeColor(s.bg),
	}
}

// describeColor distinguishes an ANSI palette slot from an RGB approximation.
func describeColor(c color.Color) string {
	switch c := c.(type) {
	case ansi.BasicColor:
		return fmt.Sprintf("ansi:%d", c)
	case ansi.IndexedColor:
		return fmt.Sprintf("ansi:%d", c)
	case nil:
		return "default"
	default:
		r, g, b, _ := c.RGBA()
		return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
	}
}

// cellStyle tracks the active colors while reading terminal SGR parameters.
type cellStyle struct {
	// fg is the currently active foreground color, or nil for terminal default.
	fg color.Color
	// bg is the currently active background color, or nil for terminal default.
	bg color.Color
}

// apply retains the latest foreground and background attributes and ignores other attributes.
func (s *cellStyle) apply(params ansi.Params) {
	if len(params) == 0 {
		*s = cellStyle{}
	}
	for len(params) > 0 {
		p := params[0].Param(0)
		switch {
		case p == 0:
			*s = cellStyle{}
		case p == 39:
			s.fg = nil
		case p == 49:
			s.bg = nil
		case p >= 30 && p <= 37:
			s.fg = ansi.BasicColor(p - 30)
		case p >= 40 && p <= 47:
			s.bg = ansi.BasicColor(p - 40)
		case p >= 90 && p <= 97:
			s.fg = ansi.BasicColor(p - 90 + 8)
		case p >= 100 && p <= 107:
			s.bg = ansi.BasicColor(p - 100 + 8)
		case p == 38 || p == 48 || p == 58:
			var c color.Color
			if n := ansi.ReadStyleColor(params, &c); n > 0 {
				if p == 38 {
					s.fg = c
				} else if p == 48 {
					s.bg = c
				}
				params = params[n:]
				continue
			}
		}
		params = params[1:]
	}
}
