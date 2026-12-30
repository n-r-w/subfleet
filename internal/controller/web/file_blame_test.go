//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// TestFileBlameEmptyResult encodes a successful empty source as empty arrays rather than nulls.
func TestFileBlameEmptyResult(t *testing.T) {
	t.Parallel()
	// Arrange a valid grant for an empty source snapshot.
	svc, files := fileHandler(t)
	files.EXPECT().BlameFile(gomock.Any(), "tok").Return(FileBlameView{
		ContentHash: "snapshot",
		LineCount:   0,
		Commits:     nil,
		Blocks:      nil,
	}, nil)
	// Act through the generated blame route.
	response := fileRequest(t, svc, http.MethodGet, "tok/blame", "")
	// Assert the successful wire response is cache-free and contains arrays.
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.JSONEq(t, `{"content_hash":"snapshot","line_count":0,"commits":[],"blocks":[]}`, response.Body.String())
}

// TestFileBlameErrorResponse preserves valid-grant diagnostics and redacts invalid grants.
func TestFileBlameErrorResponse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind   error
		code   webapi.WebFileBlameErrorCode
		status int
	}{
		{ErrFileGrantInvalid, webapi.WebFileBlameErrorGrantInvalid, http.StatusNotFound},
		{ErrFilePermissionDenied, webapi.WebFileBlameErrorPermissionDenied, http.StatusForbidden},
		{ErrBlameIncompatibleContent, webapi.WebFileBlameErrorIncompatibleContent, http.StatusUnprocessableEntity},
		{ErrBlameGitUnavailable, webapi.WebFileBlameErrorGitUnavailable, http.StatusServiceUnavailable},
		{ErrBlameTimeout, webapi.WebFileBlameErrorTimeout, http.StatusGatewayTimeout},
		{ErrBlameCommandFailed, webapi.WebFileBlameErrorCommandFailed, http.StatusInternalServerError},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			t.Parallel()
			// Arrange a grant error with an underlying diagnostic and path.
			svc, files := fileHandler(t)
			const diagnostic = "additional diagnostic"
			files.EXPECT().BlameFile(gomock.Any(), "tok").Return(FileBlameView{}, &FileGrantError{
				Path: "/file.go",
				Origin: FileOrigin{
					Kind: FileOriginSession,
					ID:   "origin",
				},
				Err: errors.Join(tc.kind, errors.New(diagnostic)),
			})
			// Act through the generated route.
			response := fileRequest(t, svc, http.MethodGet, "tok/blame", "")
			// Assert status, machine code, and the appropriate grant visibility.
			require.Equal(t, tc.status, response.Code)
			var detail webapi.WebFileBlameErrorDetail
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
			require.Equal(t, tc.code, detail.Code)
			if tc.code == webapi.WebFileBlameErrorGrantInvalid {
				require.Nil(t, detail.Path)
				require.Nil(t, detail.Origin)
				require.NotContains(t, detail.Error, diagnostic)
			} else {
				require.Equal(t, new("/file.go"), detail.Path)
				require.NotNil(t, detail.Origin)
				require.Contains(t, detail.Error, diagnostic)
			}
		})
	}
}
