//go:build !integration

package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestDecodeImage checks canonical detection, upload admission, and local header inspection.
func TestDecodeImage(t *testing.T) {
	t.Parallel()
	// Arrange representative image headers, real raster samples, and non-image parts.
	var jpegData, gifData bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil))
	require.NoError(t, gif.Encode(&gifData, image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black}), nil))
	pngData := uploadPNG(t, 2, 2)
	apng := slices.Concat(pngData[:33], pngChunk("acTL", []byte{0, 0, 0, 1, 0, 0, 0, 0}), pngData[33:])
	opaque := []byte{0, 0xff, 0xbe, 0xa2, 0, 0x88}
	bomSVG := []byte("\xef\xbb\xbf \n<?xml version=\"1.0\"?><!-- demo --><svg/>")
	for _, tc := range []struct {
		name, claim, media string
		data               []byte
		dimension          int32
	}{
		{"canonical PNG", "image/x-browser-label", "image/png", pngData, 2},
		{"JPEG", "", "image/jpeg", jpegData.Bytes(), 2},
		{"GIF", "", "image/gif", gifData.Bytes(), 2},
		{"animated PNG", "image/apng", "image/png", apng, 2},
		{"WebP", "", "image/webp", []byte("RIFF\x18\x00\x00\x00WEBPVP8 "), 0},
		{"BMP", "", "image/bmp", []byte("BM\x3a\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00"), 0},
		{"TIFF", "", "image/tiff", []byte("II*\x00\x08\x00\x00\x00"), 0},
		{"AVIF", "", "image/avif", []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00mif1avif"), 0},
		{"HEIC", "", "image/heic", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), 0},
		{"HEIF", "", "image/heif", []byte("\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00mif1mif1"), 0},
		{"SVG", "", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0},
		{"BOM comment-prefixed SVG", "", "image/svg+xml", bomSVG, 0},
		{"minimal SVG", "", "image/svg+xml", []byte(`<svg/>`), 0},
		{"non-SVG XML child", "image/svg+xml", "", []byte(`<doc><svg/></doc>`), 0},
		{"non-SVG XML comment", "image/svg+xml", "", []byte(`<doc><!-- <svg/> --></doc>`), 0},
		{"prose before SVG", "image/svg+xml", "", []byte(`this note illustrates <svg/>`), 0},
		{"JPEG XL codestream", "", "image/jxl", []byte{0xff, 0x0a, 0x00, 0x00}, 0},
		{"opaque declared image", "image/x-camera", "image/x-camera", opaque, 0},
		{"spoofed JPEG XL", "image/jxl", "", opaque, 0},
		{"spoofed BMP alias", "image/x-bmp", "", opaque, 0},
		{"spoofed APNG alias", "image/vnd.mozilla.apng", "", opaque, 0},
		{"spoofed raster", "image/png", "", opaque, 0},
		{"spoofed SVG", "image/svg+xml", "", opaque, 0},
		{"non-image with image claim", "image/x-camera", "", []byte("%PDF-1.7\n"), 0},
		{"empty", "image/x-camera", "", nil, 0},
		{"malformed MIME", "image/png; oops", "", pngData, 0},
		{"bare token MIME", "image", "", pngData, 0},
		{"truncated PNG", "", "", pngData[:10], 0},
		{"truncated JPEG", "", "", jpegData.Bytes()[:5], 0},
		{"truncated GIF", "", "", gifData.Bytes()[:7], 0},
		{"large dimensions", "", "image/png", uploadPNG(t, 10000, 10000), 10000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			addUpload(t, writer, tc.claim, tc.data)
			require.NoError(t, writer.Close())
			// Act by parsing a normal multipart image submission.
			got, err := readImages(multipart.NewReader(&body, writer.Boundary()))
			// Assert admission and the complete unmodified attachment metadata.
			if tc.media == "" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.NotEmpty(t, got[0].ID)
			require.Equal(t, tc.media, got[0].MediaType)
			require.Equal(t, tc.data, got[0].Data)
			require.Equal(t, int64(len(tc.data)), got[0].Size)
			require.Equal(t, tc.dimension, got[0].Width)
			require.Equal(t, tc.dimension, got[0].Height)
		})
	}
}

// TestLargeMultipartUpload checks multipart admission with more than four images and large parts.
func TestLargeMultipartUpload(t *testing.T) {
	t.Parallel()
	// Arrange a well-formed submission with three parts exceeding five MiB and five images overall.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField(fieldMetadata, `{"text":"inspect"}`))
	pngData := uploadPNG(t, 2, 2)
	large := append(bytes.Clone(pngData), make([]byte, 5<<20)...)
	for _, data := range [][]byte{large, large, large, pngData, pngData} {
		addUpload(t, writer, "image/png", data)
	}
	require.NoError(t, writer.Close())
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/web/tasks/chat/messages", &body)
	req.Header.Set(contentTypeHeader, writer.FormDataContentType())
	req.Pattern = sendPattern
	rec := httptest.NewRecorder()
	var images []chat.ImageInput
	var parseErr error
	ran := false
	handler := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ran = true
		reader, err := r.MultipartReader()
		if err != nil {
			parseErr = err
			return
		}
		var metadata map[string]string
		if err = readMetadata(reader, &metadata); err != nil {
			parseErr = err
			return
		}
		images, parseErr = readImages(reader)
	})
	// Act through the multipart middleware and parser together.
	validateMultipart(handler).ServeHTTP(rec, req)
	// Assert the full request is admitted.
	require.True(t, ran, rec.Body.String())
	require.NoError(t, parseErr)
	require.Len(t, images, 5)
	require.Equal(t, int64(len(large)), images[0].Size)
}

// TestSaveSteeringUpload preserves correction identity and ordered retained and uploaded parts.
func TestSaveSteeringUpload(t *testing.T) {
	t.Parallel()
	// Arrange a correction save that interleaves a replacement upload between retained images.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	const metadata = `{"operation_id":"mutation","edit_owner":"tab","expected_revision":5,` +
		`"text":"continue","image_ids":["before","","after"]}`
	require.NoError(t, writer.WriteField(fieldMetadata, metadata))
	data := uploadPNG(t, 2, 2)
	addUpload(t, writer, "image/png", data)
	require.NoError(t, writer.Close())
	executor := NewMockWorkbenchUsecase(gomock.NewController(t))
	executor.EXPECT().
		Execute(t.Context(), gomock.Any()).
		DoAndReturn(func(_ context.Context, cmd Command) (chat.Receipt, error) {
			// Assert the correction target is not substituted for the receipt identity.
			require.Equal(t, chat.SteerSave, cmd.Kind)
			require.Equal(t, "mutation", cmd.ID)
			require.Equal(t, "correction", cmd.CorrectionID)
			require.Equal(t, "task", cmd.Target)
			require.Equal(t, "tab", cmd.EditOwner)
			require.EqualValues(t, 5, cmd.Revision)
			require.Len(t, cmd.Images, 3)
			require.Equal(t, "before", cmd.Images[0].ID)
			require.Equal(t, data, cmd.Images[1].Data)
			require.Equal(t, "after", cmd.Images[2].ID)
			return chat.Receipt{}, nil
		})
	var svc Service
	svc.workbench = executor

	// Act by invoking the multipart correction handler.
	response, err := svc.SaveSteering(t.Context(), webapi.SaveSteeringRequestObject{
		Id:          "task",
		OperationId: "correction",
		Body:        multipart.NewReader(&body, writer.Boundary()),
	})

	// Assert that valid request metadata and images were admitted.
	require.NoError(t, err)
	require.IsType(t, webapi.SaveSteering202JSONResponse{}, response)
}

// addUpload adds one part, leaving its MIME header unset when the client has no claim.
func addUpload(t *testing.T, w *multipart.Writer, claim string, data []byte) {
	t.Helper()
	headers := make(textproto.MIMEHeader)
	headers.Set("Content-Disposition", `form-data; name="images"; filename="photo"`)
	if claim != "" {
		headers.Set(contentTypeHeader, claim)
	}
	p, err := w.CreatePart(headers)
	require.NoError(t, err)
	_, err = p.Write(data)
	require.NoError(t, err)
}

// uploadPNG produces a small PNG or a large-dimension header fixture without allocating its pixels.
func uploadPNG(t *testing.T, width, height uint32) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	raw := b.Bytes()
	if width == 2 && height == 2 {
		return raw
	}
	header := bytes.Clone(raw[16:29])
	binary.BigEndian.PutUint32(header[:4], width)
	binary.BigEndian.PutUint32(header[4:8], height)
	return slices.Concat(raw[:8], pngChunk("IHDR", header), raw[33:])
}

// pngChunk encodes the kind, payload, and checksum for a fixture chunk.
func pngChunk(kind string, data []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(chunk, kind...)
	chunk = append(chunk, data...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}
