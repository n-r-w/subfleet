//go:build integration

// Package upload encodes Workbench requests for generated-client integration tests.
package upload

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"mime/multipart"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// Body writes the metadata before any uploaded file.
func Body(t *testing.T, metadata any, images ...[]byte) (string, *bytes.Buffer) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	data, err := json.Marshal(metadata)
	require.NoError(t, err)
	require.NoError(t, writer.WriteField("metadata", string(data)))
	for _, image := range images {
		part, e := writer.CreateFormFile("images", "clipboard")
		require.NoError(t, e)
		_, e = part.Write(image)
		require.NoError(t, e)
	}
	require.NoError(t, writer.Close())
	return writer.FormDataContentType(), &body
}

// SendMessage exercises the generated multipart operation.
func SendMessage(
	ctx context.Context,
	t *testing.T,
	c *operator.ClientWithResponses,
	id string,
	v operator.WebMessage,
	images ...[]byte,
) (*operator.SendMessageResponse, error) {
	t.Helper()
	media, body := Body(t, v, images...)
	return c.SendMessageWithBodyWithResponse(ctx, id, media, body)
}

// QueueMessage exercises the generated multipart operation.
func QueueMessage(
	ctx context.Context,
	t *testing.T,
	c *operator.ClientWithResponses,
	id string,
	v operator.WebQueuedMessage,
	images ...[]byte,
) (*operator.QueueMessageResponse, error) {
	t.Helper()
	media, body := Body(t, v, images...)
	return c.QueueMessageWithBodyWithResponse(ctx, id, media, body)
}

// EditQueuedMessage exercises the generated multipart operation.
func EditQueuedMessage(
	ctx context.Context,
	t *testing.T,
	c *operator.ClientWithResponses,
	id string,
	item int64,
	v operator.WebEditMessage,
	images ...[]byte,
) (*operator.EditQueuedMessageResponse, error) {
	t.Helper()
	media, body := Body(t, v, images...)
	return c.EditQueuedMessageWithBodyWithResponse(ctx, id, item, media, body)
}
