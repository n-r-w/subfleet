//go:build integration

// Package operator supplies the live daemon probes not covered by the HTTP presets.
package operator

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/n-r-w/itestkit/v2"
	"github.com/n-r-w/itestkit/v2/httpkit"
)

// Image uploads use a JSON metadata field followed by ordered file parts.
const (
	imageMetadataField = "metadata"
	imageFileField     = "images"
	imageJPEGShort     = ".jpg"
	imageJPEGLong      = ".jpeg"
	imageSVG           = ".svg"
	imageSVGStart      = `<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"`
	imageSVGFixture    = imageSVGStart + `/>`
	imageWideWireSVG   = "large.svg"
	imageSVGCommentLen = 12 << 20
	imageTallFixture   = "high-resolution.png"
	imageTallPixels    = 5000
)

// imageRequest keeps metadata structured until the case runner resolves templates.
type imageRequest struct {
	// Request is the native request; its JSON body becomes the metadata form field.
	Request httpkit.Request `json:"request"`
	// Images lists the synthetic files in upload order.
	Images []string `json:"images"`
	// ImageWidth sets the generated image width; zero uses one pixel.
	ImageWidth int `json:"image_width"`
}

// ImageHandler generates test images and delegates multipart assembly and transport to httpkit.
func ImageHandler[C any](options ...httpkit.Option) itestkit.Handler[C] {
	call := httpkit.NewCallHandler[C](options...)
	return itestkit.JSONHandler(func(ctx context.Context, harness C, in imageRequest) (any, error) {
		files := make([]httpkit.MultipartFile, 0, len(in.Images))
		for _, name := range in.Images {
			content, err := encodeImage(name, in.ImageWidth)
			if err != nil {
				return nil, err
			}
			files = append(files, httpkit.MultipartFile{
				Field: imageFileField, Filename: name, ContentType: "", Text: nil,
				Base64: &content, Generator: "", Args: nil,
			})
		}
		in.Request.Multipart = &httpkit.Multipart{
			Fields: map[string]string{imageMetadataField: string(in.Request.Body)},
			Files:  files,
		}
		in.Request.Body = nil
		return call.Invoke(ctx, harness, &in.Request)
	})
}

// encodeImage produces deterministic test images, including a compact high-resolution PNG.
func encodeImage(name string, width int) (string, error) {
	var body bytes.Buffer
	var err error
	switch {
	case name == imageWideWireSVG:
		// The valid SVG exceeds 12 MiB before base64 encoding without shipping a large fixture.
		body.WriteString(imageSVGStart + `><!--` + strings.Repeat("x", imageSVGCommentLen) + `--></svg>`)
	case strings.HasSuffix(name, imageSVG):
		return base64.StdEncoding.EncodeToString([]byte(imageSVGFixture)), nil
	case name == imageTallFixture:
		pixels := image.NewPaletted(image.Rect(0, 0, imageTallPixels, imageTallPixels), color.Palette{color.Black})
		err = png.Encode(&body, pixels)
	default:
		pixels := image.NewRGBA(image.Rect(0, 0, max(1, width), 1))
		if strings.HasSuffix(name, imageJPEGShort) || strings.HasSuffix(name, imageJPEGLong) {
			err = jpeg.Encode(&body, pixels, nil)
		} else {
			err = png.Encode(&body, pixels)
		}
	}
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(body.Bytes()), nil
}
