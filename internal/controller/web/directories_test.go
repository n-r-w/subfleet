//go:build !integration

package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestDirectoryResponses verifies query defaults, empty lists and original error details.
func TestDirectoryResponses(t *testing.T) {
	t.Parallel()
	// Arrange the strict router with a workbench that rejects a path and reports an unexpected failure.
	wb := NewMockWorkbenchUsecase(gomock.NewController(t))
	svc := New(config.WebModeLocal, "127.0.0.1:7337", nil, nil, nil, wb, nil, nil)
	const route = "/api/v1/web/directories"
	wb.EXPECT().ListDirectories(gomock.Any(), "", false).Return(DirectoryListing{
		Path:       "/",
		HomePath:   "",
		ParentPath: mo.None[string](),
		IsRoot:     true,
		Entries:    nil,
	}, nil)
	wb.EXPECT().ListDirectories(gomock.Any(), "/locked", true).Return(DirectoryListing{}, CommandError{
		Cause:    errors.New("open /locked: permission denied"),
		Field:    "path",
		Recovery: "Choose another path.",
		Conflict: false,
		Current:  mo.None[chat.State](),
	})
	wb.EXPECT().ListDirectories(gomock.Any(), "/fault", false).Return(DirectoryListing{}, errors.New("device fault"))

	// Act through the generated route.
	for _, tc := range []struct {
		query  string
		status int
		body   string
	}{
		{"", http.StatusOK, `"entries":[]`},
		{"?path=/locked&show_hidden=true", http.StatusBadRequest, "open /locked: permission denied"},
		{"?path=/fault", http.StatusInternalServerError, "device fault"},
	} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, route+tc.query, nil))
		// Assert each response retains transport semantics and diagnostics.
		require.Equal(t, tc.status, rec.Code)
		require.Contains(t, rec.Body.String(), tc.body)
	}
}
