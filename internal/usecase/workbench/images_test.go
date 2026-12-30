//go:build !integration

package workbench

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestMessageImageMissing maps an unknown conversation part to the Workbench not-found contract.
func TestMessageImageMissing(t *testing.T) {
	t.Parallel()
	// Arrange an inspection lookup that cannot find this part under its conversation.
	reads := NewMockInspection(gomock.NewController(t))
	reads.EXPECT().ReadImage(t.Context(), "chat", "part").Return(chat.ImageBlob{}, chat.ErrUnknown)
	svc := New(nil, nil, reads, nil, nil, nil)
	// Act by requesting the missing part.
	blob, err := svc.MessageImage(t.Context(), "chat", "part")
	// Assert the read is classified as not found with no image payload.
	require.ErrorIs(t, err, web.ErrUnknownTask)
	require.Empty(t, blob)
}
