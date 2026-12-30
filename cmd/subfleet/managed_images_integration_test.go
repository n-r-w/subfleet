//go:build integration

package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// fixtureSVG is a vector attachment that native peers can convert or reject.
const fixtureSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="128" height="72"/>`

// wideSteeringScreenshot crosses Pi's resize boundary on the width axis (2560 × 1440).
//
//go:embed testdata/steering-wide.png
var wideSteeringScreenshot []byte

// tallSteeringScreenshot crosses Pi's resize boundary on the height axis (1440 × 2560).
//
//go:embed testdata/steering-tall.png
var tallSteeringScreenshot []byte

// screenshot encodes a tiny image accepted by the managed drivers.
func screenshot(t *testing.T, format string) []byte {
	t.Helper()
	var b bytes.Buffer
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	if format == "png" {
		require.NoError(t, png.Encode(&b, src))
	} else {
		require.NoError(t, jpeg.Encode(&b, src, nil))
	}
	return b.Bytes()
}

func assertNativeImage(t *testing.T, v any, format string) {
	t.Helper()
	require.Equal(
		t,
		map[string]any{
			"type": "image",
			"url":  "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(screenshot(t, format)),
		},
		v,
	)
}

func verifyPart(t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id, part string, want []byte) {
	t.Helper()
	v, err := c.GetMessageImageWithResponse(ctx, id, part)
	require.NoError(t, err)
	if want == nil {
		require.NotNil(t, v.JSON404)
		return
	}
	require.Equal(t, 200, v.StatusCode())
	require.Equal(t, want, v.Body)
	require.Equal(t, "no-store", v.HTTPResponse.Header.Get("Cache-Control"))
}

// checkImageEdit replaces one attachment while retaining another and verifies item and owner scope.
func checkImageEdit(t *testing.T, ctx context.Context, c *operator.ClientWithResponses, id string) {
	t.Helper()
	// Arrange two pending items and a retry with a changed binary payload.
	pngFile, jpegFile := screenshot(t, "png"), screenshot(t, "jpeg")
	b := operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "images",
		Text:        "",
	}
	q, err := upload.QueueMessage(ctx, t, c, id, b, pngFile, jpegFile)
	require.NoError(t, err)
	require.NotNil(t, q.JSON202, string(q.Body))
	retry, err := upload.QueueMessage(ctx, t, c, id, b, pngFile, jpegFile)
	require.NoError(t, err)
	require.NotNil(t, retry.JSON202, string(retry.Body))
	require.NotEmpty(t, q.JSON202.Images)
	require.NotNil(t, q.JSON202.QueueRevision)
	want := *q.JSON202
	want.Images = nil
	want.QueueRevision = nil
	require.Equal(t, &want, retry.JSON202)
	conflict, err := upload.QueueMessage(ctx, t, c, id, b, jpegFile, pngFile)
	require.NoError(t, err)
	require.NotNil(t, conflict.JSON409)
	other, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
		Binding:     nil,
		OperationId: "other",
		Text:        "",
	}, pngFile)
	require.NoError(t, err)
	require.NotNil(t, other.JSON202)
	state, err := c.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotContains(t, string(state.Body), base64.StdEncoding.EncodeToString(pngFile))
	items := state.JSON200.Chat.Controls.Queue
	require.Len(t, items, 2)
	first, second := items[0], items[1]
	require.Len(t, first.Images, 2)
	require.Len(t, second.Images, 1)
	keep, drop := first.Images[1].Id, first.Images[0].Id
	verifyPart(t, ctx, c, id, keep, jpegFile)
	verifyPart(t, ctx, c, "other", keep, nil)
	// Act on an empty edit, a foreign reference and a duplicate part.
	paused, err := c.PauseQueueWithResponse(ctx, id, operator.WebPauseQueue{
		EditOwner:   "tab",
		OperationId: "hold",
		ItemId:      first.Id,
		Revision:    first.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, paused.JSON202)
	edit := operator.WebEditMessage{
		Binding:     nil,
		EditOwner:   "tab",
		OperationId: "edit",
		Revision:    *paused.JSON202.Revision,
		Text:        "",
		ImageIds:    []string{},
	}
	for _, ids := range [][]string{{}, {second.Images[0].Id}, {keep, keep}} {
		edit.ImageIds = ids
		bad, e := upload.EditQueuedMessage(ctx, t, c, id, first.Id, edit)
		require.NoError(t, e)
		require.Contains(t, []int{400, 409}, bad.StatusCode())
	}
	// Act with a retained JPEG and a new PNG, then retry after the old revision has gone.
	edit.Text = "B"
	edit.ImageIds = []string{keep, ""}
	for range 2 {
		saved, e := upload.EditQueuedMessage(ctx, t, c, id, first.Id, edit, pngFile)
		require.NoError(t, e)
		require.NotNil(t, saved.JSON202, string(saved.Body))
	}
	withdrawn, err := c.WithdrawMessageWithResponse(ctx, id, second.Id, &operator.WithdrawMessageParams{
		OperationId: "remove",
		Revision:    second.Revision,
	})
	require.NoError(t, err)
	require.NotNil(t, withdrawn.JSON202)
	// Assert only referenced bytes remain, preserving the original ID of the retained image.
	verifyPart(t, ctx, c, id, drop, nil)
	verifyPart(t, ctx, c, id, second.Images[0].Id, nil)
	verifyPart(t, ctx, c, id, keep, jpegFile)
}
