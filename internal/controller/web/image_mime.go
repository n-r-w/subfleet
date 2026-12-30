package web

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// Image media types with special handling on upload or retrieval.
const (
	imagePrefix   = "image/"
	anyImageMedia = "image/*"
	pngMedia      = "image/png"
	apngMedia     = "image/apng"
	jpegMedia     = "image/jpeg"
	jpgMedia      = "image/jpg"
	gifMedia      = "image/gif"
	svgMedia      = "image/svg+xml"
	svgNamespace  = "http://www.w3.org/2000/svg"
	svgRoot       = "svg"
	// svgProbeBytes bounds root recognition, not the size of the image.
	svgProbeBytes = 64 << 10
)

// admitImageMIME prefers recognized bytes to a header claim, allowing a claim only for opaque image formats.
func admitImageMIME(data []byte, claims []string) (string, error) {
	var claimed string
	if len(claims) > 1 {
		return "", errors.New("multiple image content types")
	}
	if len(claims) == 1 {
		media, _, err := mime.ParseMediaType(claims[0])
		if err != nil {
			return "", fmt.Errorf("invalid image content type: %w", err)
		}
		if !strings.Contains(media, "/") {
			return "", errors.New("invalid image content type: missing subtype")
		}
		claimed = media
	}
	detected, err := recognizeImageMIME(data)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(detected, imagePrefix) {
		return detected, nil
	}
	if claimed == jpgMedia {
		claimed = jpegMedia
	}
	if detected == binaryMedia && strings.HasPrefix(claimed, imagePrefix) && claimed != anyImageMedia &&
		!requiresImageSignature(claimed) {
		return claimed, nil
	}
	return "", errors.New("expected an image")
}

// recognizeImageMIME canonicalizes detector output and checks the actual root of possible SVG documents.
func recognizeImageMIME(data []byte) (string, error) {
	media, _, err := mime.ParseMediaType(mimetype.Detect(data).String())
	if err != nil {
		return "", fmt.Errorf("invalid detected image content type: %w", err)
	}
	const (
		plain          = "text/plain"
		html           = "text/html"
		textXML        = "text/xml"
		applicationXML = "application/xml"
	)
	switch media {
	case apngMedia:
		return pngMedia, nil
	case svgMedia, plain, html, textXML, applicationXML:
		if hasSVGRoot(data) {
			return svgMedia, nil
		}
		return plain, nil
	default:
		return media, nil
	}
}

// hasSVGRoot recognizes SVG only at the first element after optional XML prolog, not after prose or another root.
func hasSVGRoot(data []byte) bool {
	utf8BOM := []byte{0xEF, 0xBB, 0xBF}
	data = bytes.TrimPrefix(data, utf8BOM)
	d := xml.NewDecoder(io.LimitReader(bytes.NewReader(data), svgProbeBytes))
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		switch token := tok.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(token)) > 0 {
				return false
			}
		case xml.StartElement:
			return token.Name.Local == svgRoot && (token.Name.Space == "" || token.Name.Space == svgNamespace)
		}
	}
}

// requiresImageSignature prevents accepting opaque bytes labeled as a reliably recognized format.
func requiresImageSignature(media string) bool {
	if known := mimetype.Lookup(media); known != nil {
		media = known.String()
	}
	const (
		webp         = "image/webp"
		bmp          = "image/bmp"
		tiff         = "image/tiff"
		avif         = "image/avif"
		heic         = "image/heic"
		heicSequence = "image/heic-sequence"
		heif         = "image/heif"
		heifSequence = "image/heif-sequence"
		ico          = "image/x-icon"
		icoAlias     = "image/vnd.microsoft.icon"
		jxl          = "image/jxl"
	)
	switch media {
	case pngMedia, apngMedia, jpegMedia, gifMedia, svgMedia, webp, bmp, tiff, avif,
		heic, heicSequence, heif, heifSequence, ico, icoAlias, jxl:
		return true
	default:
		return false
	}
}
