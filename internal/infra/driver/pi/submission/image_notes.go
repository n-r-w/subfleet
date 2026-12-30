package submission

import (
	"bytes"
	"image"
	_ "image/jpeg" // Register Pi's JPEG resize output for header inspection.
	_ "image/png"  // Register Pi's PNG resize output for header inspection.
	"regexp"
	"strconv"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
)

// Pi separates the submitted body from its ordered image notes with a blank line.
const imageNotesSeparator = "\n\n"

// Pi image media types used for native input and normalized output.
const (
	imageMIMEPrefix = "image/"
	imagePNG        = "image/png"
	imageJPEG       = "image/jpeg"
	imageGIF        = "image/gif"
	imageWebP       = "image/webp"
)

// Pi's normalization note grammar, including the displayed scale's decimal notation.
var (
	resizeNote = regexp.MustCompile(`^\[Image: original (\d+)x(\d+), displayed at (\d+)x(\d+)\. ` +
		`Multiply coordinates by \d+(?:\.\d+)? to map to original image\.\]$`)
	conversionNote = regexp.MustCompile(`^\[Image converted from (image/\S+) to (image/\S+)\.\]$`)
)

// imageDimensions records pixel dimensions, or zero when unknown.
type imageDimensions struct {
	Width  int // Width in pixels.
	Height int // Height in pixels.
}

// imageNote describes one Pi-reported conversion, resize, or omission.
type imageNote struct {
	omission  string          // Verbatim omission diagnostic when present.
	from      string          // Source media type for a conversion.
	to        string          // Result media type for a conversion.
	original  imageDimensions // Reported original dimensions for a resize.
	displayed imageDimensions // Reported output dimensions for a resize.
}

// parseImageNote interprets the note formats emitted by Pi's image processor.
func parseImageNote(line string) (imageNote, bool) {
	const omissionPrefix = "[Image omitted: "
	if strings.HasPrefix(line, omissionPrefix) && strings.HasSuffix(line, "]") {
		return imageNote{
			omission:  line,
			from:      "",
			to:        "",
			original:  imageDimensions{},
			displayed: imageDimensions{},
		}, true
	}
	if parts := conversionNote.FindStringSubmatch(line); parts != nil {
		return imageNote{
			omission:  "",
			from:      parts[1],
			to:        parts[2],
			original:  imageDimensions{},
			displayed: imageDimensions{},
		}, true
	}
	parts := resizeNote.FindStringSubmatch(line)
	if parts == nil {
		return imageNote{}, false
	}
	var sizes [4]int
	for i, part := range parts[1:] {
		size, err := strconv.Atoi(part)
		if err != nil || size <= 0 {
			return imageNote{}, false
		}
		sizes[i] = size
	}
	return imageNote{
		omission: "",
		from:     "",
		to:       "",
		original: imageDimensions{
			Width:  sizes[0],
			Height: sizes[1],
		},
		displayed: imageDimensions{
			Width:  sizes[2],
			Height: sizes[3],
		},
	}, true
}

// splitImageNotes separates an intact user body from a suffix consisting entirely of Pi notes.
func splitImageNotes(text string) (string, []imageNote) {
	body, suffix, ok := strings.CutLast(text, imageNotesSeparator)
	if !ok {
		return text, nil
	}
	var notes []imageNote
	for line := range strings.SplitSeq(suffix, "\n") {
		note, recognized := parseImageNote(line)
		if !recognized {
			return text, nil
		}
		notes = append(notes, note)
	}
	return body, notes
}

// omissionText returns the exact notices in Pi's original order.
func omissionText(notes []imageNote) string {
	var omissions []string
	for _, note := range notes {
		if note.omission != "" {
			omissions = append(omissions, note.omission)
		}
	}
	return strings.Join(omissions, "\n")
}

// matchesResize checks the delivered header and any locally known source dimensions.
func (n imageNote) matchesResize(img framing.Image, source imageDimensions) bool {
	if n.displayed.Width == 0 || !normalizedImageMIME(img.MIME) {
		return false
	}
	if source.Width > 0 && source.Height > 0 && source != n.original &&
		(source.Width != n.original.Height || source.Height != n.original.Width) {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	return err == nil && img.MIME == imageMIMEPrefix+format && cfg.Width == n.displayed.Width &&
		cfg.Height == n.displayed.Height
}

// matchesConversion requires Pi's reported source and final media types to match the corresponding blocks.
func (n imageNote) matchesConversion(want, got string) bool {
	return n.from == want && n.to == got && normalizedImageMIME(got)
}

// normalizedImageMIME reports whether Pi can produce this MIME type after conversion or resize.
func normalizedImageMIME(mime string) bool {
	return mime == imagePNG || mime == imageJPEG
}

// nativeImageMIME reports whether Pi can accept this input without a conversion note.
func nativeImageMIME(mime string) bool {
	return normalizedImageMIME(mime) || mime == imageGIF || mime == imageWebP
}
