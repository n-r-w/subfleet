//go:build !integration

package web

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestMessageImageHeaders covers recorded and legacy MIME types and the sandbox on the strict HTTP route.
func TestMessageImageHeaders(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, saved, want, csp string
		data                   []byte
	}{
		{"SVG", "image/svg+xml", "image/svg+xml", svgCSP, []byte(`<svg/>`)},
		{"recorded MIME", "image/heic", "image/heic", sandboxCSP, []byte{0, 1, 2}},
		{"legacy PNG", "", "image/png", sandboxCSP, []byte("\x89PNG\r\n\x1a\n")},
		{"legacy JPEG", "", "image/jpeg", sandboxCSP, []byte("\xff\xd8\xff")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a task-scoped image lookup through the generated route.
			workbench := NewMockWorkbenchUsecase(gomock.NewController(t))
			workbench.EXPECT().MessageImage(gomock.Any(), "chat", "part").Return(chat.ImageBlob{
				Data:      tc.data,
				MediaType: tc.saved,
			}, nil)
			svc := New(
				nil,
				nil,
				nil,
				workbench,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
			)
			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodGet,
				"/api/v1/web/tasks/chat/images/part",
				http.NoBody,
			)
			rec := httptest.NewRecorder()
			// Act by fetching the part.
			svc.ServeHTTP(rec, req)
			// Assert original content and security headers on the binary response.
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.want, rec.Header().Get(contentTypeHeader))
			require.Equal(t, contentTypeOptsVal, rec.Header().Get(contentTypeOptsHdr))
			require.Equal(t, tc.csp, rec.Header().Get(cspHeader))
			require.Equal(t, tc.data, rec.Body.Bytes())
		})
	}
}

// TestControlsImageLimits verifies how each support state is represented in the Web API.
func TestControlsImageLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		limits chat.ImageLimits
		want   string
	}{
		{"unsupported", chat.ImageLimits{}, ""},
		{"unbounded", chat.ImageLimits{
			Supported:     true,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		}, `{}`},
		{"published", chat.ImageLimits{
			Supported:     true,
			MaxPerMessage: mo.Some[int32](20),
			MaxPerRequest: mo.Some[int32](15),
		}, `{"max_per_message":20,"max_per_request":15}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a ready chat using the default model.
			var s chat.State
			s.Status = chat.Ready
			s.Controls.Capabilities.Images = map[string]chat.ImageLimits{"": tc.limits}
			// Act by serializing its controls just as the API does.
			data, err := json.Marshal(mapControls(s, false))
			require.NoError(t, err)
			var fields map[string]jsontext.Value
			require.NoError(t, json.Unmarshal(data, &fields))
			// Assert omission and the empty object remain distinct.
			if tc.want == "" {
				require.NotContains(t, fields, "images")
				return
			}
			require.JSONEq(t, tc.want, string(fields["images"]))
		})
	}
}
