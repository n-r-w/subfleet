package web

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // Register the GIF decoder.
	_ "image/jpeg" // Register the JPEG decoder.
	_ "image/png"  // Register the PNG decoder.
	"io"
	"log/slog"
	"math"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// Multipart bounds on JSON metadata and the request fields and routes validated here.
const (
	maxMetadata         = 1 << 20
	fieldImages         = "images"
	fieldMetadata       = "metadata"
	sendPattern         = "POST /api/v1/web/tasks/{id}/messages"
	queuePattern        = "POST /api/v1/web/tasks/{id}/queue"
	editPattern         = "PATCH /api/v1/web/tasks/{id}/queue/{item}"
	steeringSavePattern = "PATCH /api/v1/web/tasks/{id}/steering/{operationId}"
	multipartMedia      = "multipart/form-data"
	boundaryParam       = "boundary"
)

// validateMultipart checks headers before the strict handler opens the multipart reader.
func validateMultipart(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Pattern {
		case sendPattern, queuePattern, editPattern, steeringSavePattern:
			media, params, err := mime.ParseMediaType(r.Header.Get(contentTypeHeader))
			if err != nil || media != multipartMedia || params[boundaryParam] == "" {
				writeUploadError(w, r, errors.New("expected multipart/form-data with a boundary"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// writeUploadError writes an HTTP 400 WebCommandError attributed to the images field.
func writeUploadError(w http.ResponseWriter, r *http.Request, err error) {
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(http.StatusBadRequest)
	if writeErr := json.MarshalWrite(w, uploadError(fieldImages, err)); writeErr != nil {
		slog.ErrorContext(r.Context(), "write upload error", "error", writeErr)
	}
}

// uploadError builds a WebCommandError for multipart upload validation failures.
func uploadError(field string, err error) webapi.WebCommandError {
	const recovery = "Correct the message or remove invalid images and try again."
	return webapi.WebCommandError{
		Error:    err.Error(),
		Field:    &field,
		Recovery: recovery,
		Current:  nil,
	}
}

// readMetadata reads the required first JSON metadata part and rejects unknown fields.
func readMetadata(reader *multipart.Reader, v any) error {
	p, err := reader.NextRawPart()
	if err != nil {
		return err
	}
	if p.FormName() != fieldMetadata {
		return errors.New("expected JSON metadata first")
	}
	data, err := readPart(p, maxMetadata)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v, json.RejectUnknownMembers(true))
}

// readPart reads a multipart part up to limit bytes, returning an error if exceeded.
func readPart(p *multipart.Part, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(p, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("part exceeds %d bytes", limit)
	}
	return data, nil
}

// readImages reads uploaded images and merges existing IDs on edit.
func (cmd *Command) readImages(reader *multipart.Reader, ids []string) *webapi.WebCommandError {
	images, err := readImages(reader)
	if err == nil && (cmd.Kind == chat.Edit || cmd.Kind == chat.SteerSave) {
		images, err = editImages(ids, images)
	}
	if err != nil {
		return new(uploadError(fieldImages, err))
	}
	cmd.Images = images
	return nil
}

// editImages aligns retained image IDs with newly uploaded replacement images in order.
func editImages(ids []string, uploads []chat.ImageInput) ([]chat.ImageInput, error) {
	if ids == nil {
		return nil, errors.New("supply the final image_ids list")
	}
	var parts []chat.ImageInput
	for _, id := range ids {
		var part chat.ImageInput
		if id != "" {
			part.ID = id
		} else {
			if len(uploads) == 0 {
				return nil, errors.New("missing replacement image")
			}
			part, uploads = uploads[0], uploads[1:]
		}
		parts = append(parts, part)
	}
	if len(uploads) != 0 {
		return nil, errors.New("unreferenced replacement image")
	}
	return parts, nil
}

// readImages consumes the image parts in order, preserving the original bytes.
func readImages(reader *multipart.Reader) ([]chat.ImageInput, error) {
	var parts []chat.ImageInput
	for {
		p, err := reader.NextRawPart()
		if err == io.EOF { //nolint:errorlint // multipart wraps EOF for truncated bodies; only bare EOF ends a valid upload.
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		if p.FormName() != fieldImages {
			return nil, fmt.Errorf("unexpected field %q", p.FormName())
		}
		input, err := decodeImage(p)
		if err != nil {
			return nil, fmt.Errorf("image %d: %w", len(parts)+1, err)
		}
		parts = append(parts, input)
	}
}

// decodeImage preserves the original bytes and validates supported raster headers without decoding pixels.
func decodeImage(p *multipart.Part) (chat.ImageInput, error) {
	data, err := io.ReadAll(p)
	if err != nil {
		return chat.ImageInput{}, err
	}
	if len(data) == 0 {
		return chat.ImageInput{}, errors.New("empty image")
	}
	media, err := admitImageMIME(data, p.Header.Values(contentTypeHeader))
	if err != nil {
		return chat.ImageInput{}, err
	}
	width, height, err := imageDimensions(data, media)
	if err != nil {
		return chat.ImageInput{}, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return chat.ImageInput{}, err
	}
	metadata := chat.Image{
		ID:        id.String(),
		MediaType: media,
		Size:      int64(len(data)),
		Width:     width,
		Height:    height,
	}
	return chat.ImageInput{
		Image: metadata,
		Data:  data,
	}, nil
}

// imageDimensions validates the headers of locally inspected raster formats.
func imageDimensions(data []byte, media string) (width, height int32, err error) {
	switch media {
	case pngMedia, jpegMedia, gifMedia:
		cfg, _, decodeErr := image.DecodeConfig(bytes.NewReader(data))
		if decodeErr != nil {
			return 0, 0, decodeErr
		}
		if cfg.Width <= 0 || cfg.Height <= 0 {
			return 0, 0, errors.New("image dimensions must be positive")
		}
		// Metadata has a narrower range than the decoder; that does not restrict admission.
		if cfg.Width <= math.MaxInt32 && cfg.Height <= math.MaxInt32 {
			return int32(cfg.Width), int32(cfg.Height), nil
		}
	}
	return 0, 0, nil
}
