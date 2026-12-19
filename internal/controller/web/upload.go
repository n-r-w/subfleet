package web

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // Register the JPEG decoder.
	_ "image/png"  // Register the PNG decoder.
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// Multipart upload limits, field names, and HTTP route patterns enforced by limitUploads.
const (
	uploadDeadline = 60 * time.Second
	maxMetadata    = 1 << 20
	maxFraming     = 64 << 10
	maxUpload      = chat.MaxTotalBytes + maxMetadata + maxFraming
	fieldImages    = "images"
	fieldMetadata  = "metadata"
	fieldText      = "text"
	sendPattern    = "POST /api/v1/web/tasks/{id}/messages"
	queuePattern   = "POST /api/v1/web/tasks/{id}/queue"
	editPattern    = "PATCH /api/v1/web/tasks/{id}/queue/{item}"
)

// limitUploads validates multipart headers, size limits, and read deadlines before parsing uploads.
// Both mounts run this middleware before the strict handler opens the multipart reader.
func limitUploads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Pattern {
		case sendPattern, queuePattern, editPattern:
			media, params, err := mime.ParseMediaType(r.Header.Get(contentTypeHeader))
			if err != nil || media != "multipart/form-data" || params["boundary"] == "" {
				writeUploadError(w, r, errors.New("expected multipart/form-data with a boundary"))
				return
			}
			if r.ContentLength > maxUpload {
				writeUploadError(w, r, errors.New("message exceeds upload limit"))
				return
			}
			if err = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadDeadline)); err != nil {
				writeWebError(r.Context(), w, http.StatusInternalServerError, err)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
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

// readImages validates command text, reads uploaded images, and merges existing IDs on edit.
func (cmd *Command) readImages(reader *multipart.Reader, ids []string) *webapi.WebCommandError {
	if chat.Reserved(cmd.Text) {
		return new(uploadError(fieldText, errors.New("local commands cannot be submitted")))
	}
	images, err := readImages(reader)
	if err == nil && cmd.Kind == chat.Edit {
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
	if ids == nil || len(ids) > chat.MaxImages {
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

// readImages reads and decodes up to chat.MaxImages image parts within the total byte budget.
func readImages(reader *multipart.Reader) ([]chat.ImageInput, error) {
	var parts []chat.ImageInput
	remaining := int64(chat.MaxTotalBytes)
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
		if len(parts) == chat.MaxImages {
			return nil, fmt.Errorf("at most %d images", chat.MaxImages)
		}
		input, err := decodeImage(p, min(remaining, chat.MaxImageBytes))
		if err != nil {
			return nil, fmt.Errorf("image %d: %w", len(parts)+1, err)
		}
		remaining -= int64(input.Size)
		parts = append(parts, input)
	}
}

// decodeImage validates media type, dimensions, and decodability for one uploaded image part.
func decodeImage(p *multipart.Part, limit int64) (chat.ImageInput, error) {
	var input chat.ImageInput
	data, err := readPart(p, limit)
	if err != nil {
		return input, err
	}
	media := http.DetectContentType(data)
	if media != chat.PNG && media != chat.JPEG {
		return input, errors.New("expected PNG or JPEG")
	}
	if header := p.Header.Get(contentTypeHeader); header != "" {
		claimed, _, parseErr := mime.ParseMediaType(header)
		if parseErr != nil || claimed != media && claimed != "application/octet-stream" {
			return input, fmt.Errorf("content type %q does not match %s", header, media)
		}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return input, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > chat.MaxPixels/cfg.Height {
		return input, errors.New("image exceeds 24 megapixels")
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return input, err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return input, err
	}
	input.ID = id.String()
	input.MediaType = media
	input.Data = data
	input.Size = int32(len(data))    //nolint:gosec // readPart enforces the 5 MiB limit.
	input.Width = int32(cfg.Width)   //nolint:gosec // Both positive dimensions fit the pixel budget.
	input.Height = int32(cfg.Height) //nolint:gosec // Both positive dimensions fit the pixel budget.
	return input, nil
}
