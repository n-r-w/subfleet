//go:build integration

package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"

	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// TestWorkbenchUploadValidation rejects invalid content before attempting task admission.
func TestWorkbenchUploadValidation(t *testing.T) {
	t.Parallel()
	// Arrange a valid PNG, a truncated body and an oversized IHDR with a correct checksum.
	ctx := t.Context()
	daemon, stop := startWebMonitorDaemon(t, ctx, "server: {port: 0, state_dir: state}\n")
	defer stop()
	c, err := operator.NewClientWithResponses("http://" + daemon.Addr())
	require.NoError(t, err)
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	good := data.Bytes()
	large := bytes.Clone(good)
	binary.BigEndian.PutUint32(large[16:], 24000001)
	binary.BigEndian.PutUint32(large[29:], crc32.ChecksumIEEE(large[12:29]))
	tooBig := make([]byte, (5<<20)+1)
	file := tooBig[:5<<20]
	copy(file, good)
	for _, tc := range []struct {
		text, field string
		files       [][]byte
	}{
		{" /stop ", "text", [][]byte{[]byte("not an image")}},
		{"text", "images", [][]byte{[]byte("<svg/>")}},
		{"text", "images", [][]byte{good[:len(good)-5]}},
		{"text", "images", [][]byte{large}},
		{"text", "images", [][]byte{good, good, good, good, good}},
		{"text", "images", [][]byte{tooBig}},
		{"text", "images", [][]byte{file, file, file[:(2<<20)+1]}},
	} {
		// Act through the public operation, not a decoder helper.
		r, e := upload.QueueMessage(ctx, t, c, "absent", operator.WebQueuedMessage{
			OperationId: "invalid",
			Text:        tc.text,
		}, tc.files...)
		// Assert the whole message is rejected and the appropriate field is identified.
		require.NoError(t, e)
		require.NotNil(t, r.JSON400, string(r.Body))
		require.Equal(t, &tc.field, r.JSON400.Field)
	}
}

// TestWorkbenchSlowUpload lets a normal request expire while an upload is still streaming on each mount.
func TestWorkbenchSlowUpload(t *testing.T) {
	t.Parallel()
	for name, web := range map[string]string{"shared": "", "dedicated": "  web: {host: 127.0.0.1, port: 0}\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange an upload that has already reached its generated handler.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			daemon, stop := startWebMonitorDaemon(t, ctx, "server:\n  port: 0\n  state_dir: state\n"+web)
			defer stop()
			addr := daemon.WebAddr()
			begin := func(method, path, media string, size int) (net.Conn, *bufio.Reader) {
				conn, err := new(net.Dialer).DialContext(ctx, "tcp", addr)
				require.NoError(t, err)
				t.Cleanup(func() { _ = conn.Close() })
				deadline, _ := ctx.Deadline()
				require.NoError(t, conn.SetDeadline(deadline))
				_, err = fmt.Fprintf(
					conn,
					"%s /api/v1/web/tasks/absent/%s HTTP/1.1\r\nHost: %s\r\nContent-Type: %s\r\n"+
						"Content-Length: %d\r\nExpect: 100-continue\r\nConnection: close\r\n\r\n",
					method, path,
					addr,
					media,
					size,
				)
				require.NoError(t, err)
				reader := bufio.NewReader(conn)
				response, err := http.ReadResponse(reader, nil)
				require.NoError(t, err)
				closeBody(t, response)
				require.Equal(t, http.StatusContinue, response.StatusCode)
				return conn, reader
			}
			var pngFile bytes.Buffer
			require.NoError(t, png.Encode(&pngFile, image.NewRGBA(image.Rect(0, 0, 1, 1))))
			slow := func(method, path string, metadata any) func() {
				media, body := upload.Body(t, metadata, pngFile.Bytes())
				conn, reader := begin(method, path, media, body.Len())
				offset := bytes.Index(body.Bytes(), pngFile.Bytes())
				require.Positive(t, offset)
				_, err := conn.Write(body.Next(offset + 1))
				require.NoError(t, err)
				return func() {
					_, writeErr := body.WriteTo(conn)
					require.NoError(t, writeErr)
					result, readErr := http.ReadResponse(reader, nil)
					require.NoError(t, readErr)
					closeBody(t, result)
					require.Equal(t, http.StatusConflict, result.StatusCode, path)
				}
			}
			message := operator.WebQueuedMessage{
				OperationId: "slow",
				Text:        "late",
			}
			send := slow(http.MethodPost, "messages", message)
			queue := slow(http.MethodPost, "queue", message)
			edit := slow(http.MethodPatch, "queue/1", operator.WebEditMessage{
				OperationId: "edit",
				Text:        "late",
				Revision:    1,
				ImageIds:    []string{""},
			})
			// Act only after an ordinary incomplete request times out, without sleeping.
			_, ordinary := begin(http.MethodPost, "open", "application/json", 20)
			expired, err := http.ReadResponse(ordinary, nil)
			require.NoError(t, err)
			closeBody(t, expired)
			require.Equal(t, http.StatusBadRequest, expired.StatusCode)
			// Assert every upload still reaches normal task validation.
			send()
			queue()
			edit()
		})
	}
}
