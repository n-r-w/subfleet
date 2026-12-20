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
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// checkReleasedEdit keeps pending images editable across Stop, a reduced count and a text-only model.
func checkReleasedEdit(
	t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string,
	open fixtureOpen, snapshot func() *operator.WebTaskResponse, connect func() fixtureOpen, watch func(int64, string),
) {
	t.Helper()
	// Arrange three pending images on a capable handle, then release the handle.
	publishModel(t, ctx, open, 1, "vision", chat.MaxImages)
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	queued, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "queue",
		Text:        "later",
	}, data.Bytes(), data.Bytes(), data.Bytes())
	require.NoError(t, err)
	require.NotNil(t, queued.JSON202, string(queued.Body))
	item := snapshot().Chat.Controls.Queue[0]
	require.Len(t, item.Images, 3)
	publishModel(t, ctx, open, 2, "vision", 1)
	scope, err := c.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
	require.NoError(t, err)
	confirmStop(t, ctx, c, operator.WebStop{
		OperationId: "stop",
		TaskId:      id,
		SessionId:   nil,
		ScopeToken:  scope.JSON200.ScopeToken,
	}, false)

	// Act with an upload exceeding the last advertised limit.
	released := snapshot().Chat
	require.True(t, released.CanSend)
	require.False(t, released.Controls.CanResume)
	require.NotNil(t, released.Controls.Overflow)
	require.EqualValues(t, 1, released.Controls.Images.MaxCount)
	sent, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
		Binding:            nil,
		OperationId:        "image-send",
		Text:               "look",
		SteerAttempt:       nil,
		Command:            nil,
		Epoch:              nil,
		CapabilityRevision: nil,
	}, data.Bytes(), data.Bytes())
	// Assert rejection leaves the released epoch available for a queue resume.
	require.NoError(t, err)
	require.NotNil(t, sent.JSON409)
	require.Equal(t, released, snapshot().Chat)

	// Act by confirming the edit hold without a live handle.
	paused, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "released-hold",
		ItemId:      item.Id,
		Revision:    item.Revision,
	})
	// Assert the released item can still be edited at its previous revision.
	require.NoError(t, err)
	require.NotNil(t, paused.JSON202)
	require.Equal(t, released.Controls.QueueRevision+1, snapshot().Chat.Controls.QueueRevision)

	// Act with a replacement, then change only text while keeping all original images.
	edit := operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		OperationId: "replace",
		Text:        "edited",
		ImageIds:    []string{"", ""},
		Revision:    item.Revision,
	}
	replaced, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, data.Bytes(), data.Bytes())
	require.NoError(t, err)
	require.NotNil(t, replaced.JSON409)
	edit.OperationId = "edit"
	edit.ImageIds = []string{item.Images[0].Id, item.Images[1].Id, item.Images[2].Id}
	saved, err := upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))

	// Assert the same item and its attachments are still paused.
	controls := snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Id, controls.Queue[0].Id)
	require.Equal(t, edit.Text, controls.Queue[0].Text)
	require.Equal(t, item.Images, controls.Queue[0].Images)

	// Act by removing only the first image while the handle is still released.
	pauseEdit := func(op string) {
		p, e := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
			EditOwner:   "tab",
			OperationId: op,
			ItemId:      item.Id,
			Revision:    controls.Queue[0].Revision,
		})
		require.NoError(t, e)
		require.NotNil(t, p.JSON202)
	}
	pauseEdit("hold-remove")
	edit.OperationId = "remove-first"
	edit.Revision = controls.Queue[0].Revision
	edit.ImageIds = []string{item.Images[1].Id, item.Images[2].Id}
	saved, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	// Assert the paused item retains only the last two images.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	controls = snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Images[1:], controls.Queue[0].Images)

	// Act by resuming directly from release, before the next handle is ready.
	req := operator.WebResumeQueue{
		OperationId: "limited",
		Revision:    controls.QueueRevision,
	}
	limited, err := c.ResumeQueueWithResponse(ctx, id, req)
	require.NoError(t, err)
	require.NotNil(t, limited.JSON409)
	require.False(t, controls.CanResume)
	// Act by reopening without dispatch to refresh capabilities.
	opened, err := c.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "open-limited"})
	require.NoError(t, err)
	require.NotNil(t, opened.JSON202)
	require.Greater(t, opened.JSON202.Epoch, released.Epoch)
	next := connect()
	watch(0, "ready")
	require.EqualValues(t, 1, snapshot().Chat.Controls.CapabilityRevision)
	require.Equal(t, "limited", snapshot().Chat.Controls.Effective.Model)
	require.EqualValues(t, 1, snapshot().Chat.Controls.Images.MaxCount)
	// Assert the claim is held intact and no Submit ran.
	controls = snapshot().Chat.Controls
	require.True(t, controls.Paused)
	require.Len(t, controls.Queue, 1)
	require.Equal(t, item.Images[1:], controls.Queue[0].Images)

	// Arrange a text-only model in the same live session.
	publishModel(t, ctx, next, 2, "text", 0)
	require.Nil(t, snapshot().Chat.Controls.Images)

	// Act by editing the caption and removing one more image on the text-only handle.
	pauseEdit("hold-caption")
	edit.ImageIds = []string{item.Images[2].Id}
	edit.OperationId, edit.Text = "caption", "updated caption"
	edit.Revision = controls.Queue[0].Revision
	saved, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit)
	// Assert the edit succeeds without granting permission to upload or send an image.
	require.NoError(t, err)
	require.NotNil(t, saved.JSON202, string(saved.Body))
	controls = snapshot().Chat.Controls
	require.Equal(t, edit.Text, controls.Queue[0].Text)
	require.Equal(t, item.Images[2:], controls.Queue[0].Images)
	// Act by trying to add a new image alongside the retained part.
	pauseEdit("hold-append")
	edit.OperationId, edit.Revision = "append", controls.Queue[0].Revision
	edit.ImageIds = append(edit.ImageIds, "")
	replaced, err = upload.EditQueuedMessage(ctx, t, c, id, item.Id, edit, data.Bytes())
	// Assert the unsupported upload is still rejected.
	require.NoError(t, err)
	require.NotNil(t, replaced.JSON409)

	// Act by trying to deliver the edited message.
	resumed, err := c.ResumeQueueWithResponse(ctx, id, operator.WebResumeQueue{
		OperationId: "resume",
		Revision:    snapshot().Chat.Controls.QueueRevision,
	})
	require.NoError(t, err)
	require.NotNil(t, resumed.JSON409)
	// Assert preflight holds the entire edited message without a second Submit.
	held := snapshot().Chat
	require.NotNil(t, held.Controls.Overflow)
	require.True(t, held.Controls.Paused)
	require.Len(t, held.Controls.Queue, 1)
	require.Equal(t, controls.Queue[0].Text, held.Controls.Queue[0].Text)
	require.Equal(t, controls.Queue[0].Images, held.Controls.Queue[0].Images)
}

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
			Binding:     nil,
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
				Binding:     nil,
				OperationId: "slow",
				Text:        "late",
			}
			send := slow(http.MethodPost, "messages", message)
			queue := slow(http.MethodPost, "queue", message)
			edit := slow(http.MethodPatch, "queue/1", operator.WebEditMessage{
				Binding:     nil,
				EditOwner:   "tab",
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
