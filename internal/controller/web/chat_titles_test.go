//go:build !integration

package web

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

// chatTitleStatusURL locates the Web Workbench chat title status endpoint.
const chatTitleStatusURL = "/api/v1/web/chat-titles/status"

// TestGetChatTitleStatusMapsBackendsTemplateAndFailureFormatting checks status mapping and user-facing failure text.
func TestGetChatTitleStatusMapsBackendsTemplateAndFailureFormatting(t *testing.T) {
	t.Parallel()
	// Arrange a status response with eligible backends, template segments, and no failure.
	ctrl := gomock.NewController(t)
	uc := NewMockChatTitleUsecase(ctrl)
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	tpl := ChatTitlePromptTemplate{
		BeforeInstructions:      "before <project name>\n\n",
		AfterInstructions:       "\n\n---\nafter",
		EmptyInstructionsPrompt: "before <project name>\n\nempty",
		ProjectPlaceholder:      "<project name>",
	}
	uc.EXPECT().ChatTitleStatus(gomock.Any()).Return(ChatTitleStatus{
		Backends: []domaintextgen.Backend{
			{Name: "pi-fast", Available: true, Diagnostic: mo.None[string]()},
			{Name: "agy", Available: false, Diagnostic: mo.Some("binary missing")},
		},
		PromptTemplate: tpl,
		LastFailure:    mo.None[domainchattitle.Failure](),
	})

	// Act by requesting GET /api/v1/web/chat-titles/status.
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, chatTitleStatusURL, http.NoBody))

	// Assert 200 JSON maps backends, prompt template, and omits last_failure when absent.
	require.Equal(t, http.StatusOK, rec.Code)
	var body webapi.WebChatTitleStatusResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Backends, 2)
	require.Equal(t, "pi-fast", body.Backends[0].Name)
	require.True(t, body.Backends[0].Available)
	require.Nil(t, body.Backends[0].Diagnostic)
	require.Equal(t, "agy", body.Backends[1].Name)
	require.False(t, body.Backends[1].Available)
	require.NotNil(t, body.Backends[1].Diagnostic)
	require.Equal(t, "binary missing", *body.Backends[1].Diagnostic)
	require.Equal(t, tpl.BeforeInstructions, body.PromptTemplate.BeforeInstructions)
	require.Equal(t, tpl.AfterInstructions, body.PromptTemplate.AfterInstructions)
	require.Equal(t, tpl.EmptyInstructionsPrompt, body.PromptTemplate.EmptyInstructionsPrompt)
	require.Equal(t, tpl.ProjectPlaceholder, body.PromptTemplate.ProjectPlaceholder)
	require.Nil(t, body.LastFailure)

	// Arrange each failure classification and verify plain-language + verbatim diagnostic formatting.
	at := time.Date(2026, 9, 1, 12, 30, 0, 0, time.UTC)
	cases := []struct {
		name        string
		failure     domainchattitle.Failure
		wantBackend *string
		wantError   string
	}{
		{
			name: "no backend without detail",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureNoBackend,
				Backend:    mo.None[string](),
				Detail:     "",
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: nil,
			wantError:   "No eligible text-generation backend is available.",
		},
		{
			name: "no backend with detail",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureNoBackend,
				Backend:    mo.Some("codex"),
				Detail:     `text generation backend "codex" is unavailable`,
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: new("codex"),
			wantError:   `No eligible text-generation backend is available: text generation backend "codex" is unavailable`,
		},
		{
			name: "timed out without stderr",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureTimedOut,
				Backend:    mo.Some("pi-fast"),
				Detail:     "",
				Timeout:    45 * time.Second,
				OccurredAt: at,
			},
			wantBackend: new("pi-fast"),
			wantError:   "Chat title generation timed out after 45s",
		},
		{
			name: "timed out with verbatim stderr",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureTimedOut,
				Backend:    mo.Some("agy"),
				Detail:     "upstream rate limit: retry later",
				Timeout:    45 * time.Second,
				OccurredAt: at,
			},
			wantBackend: new("agy"),
			wantError:   "Chat title generation timed out after 45s: upstream rate limit: retry later",
		},
		{
			name: "inner timeout omits guessed duration",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureTimedOut,
				Backend:    mo.Some("agy"),
				Detail:     "",
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: new("agy"),
			wantError:   "Chat title generation timed out",
		},
		{
			name: "inner timeout appends distinct detail without guessed duration",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureTimedOut,
				Backend:    mo.Some("agy"),
				Detail:     "waiting for auth",
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: new("agy"),
			wantError:   "Chat title generation timed out: waiting for auth",
		},
		{
			name: "empty output",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureEmptyOutput,
				Backend:    mo.Some("pi-fast"),
				Detail:     "",
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: new("pi-fast"),
			wantError:   "Title generator returned an empty title.",
		},
		{
			name: "command failure preserves verbatim stderr",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureCommand,
				Backend:    mo.Some("codex"),
				Detail:     "HTTP 401 unauthorized: invalid API key",
				Timeout:    0,
				OccurredAt: at,
			},
			wantBackend: new("codex"),
			wantError:   "Chat title generation failed: HTTP 401 unauthorized: invalid API key",
		},
	}

	for _, tc := range cases {
		// Act by reading status for each failure kind.
		uc.EXPECT().ChatTitleStatus(gomock.Any()).Return(ChatTitleStatus{
			Backends:       nil,
			PromptTemplate: tpl,
			LastFailure:    mo.Some(tc.failure),
		})
		rec = httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, chatTitleStatusURL, http.NoBody))

		// Assert formatted failure message, backend attribution, and millisecond timestamp.
		require.Equal(t, http.StatusOK, rec.Code, tc.name)
		var resp webapi.WebChatTitleStatusResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), tc.name)
		require.NotNil(t, resp.LastFailure, tc.name)
		require.Equal(t, tc.wantBackend, resp.LastFailure.Backend, tc.name)
		require.Equal(t, tc.wantError, resp.LastFailure.Error, tc.name)
		require.Equal(t, at.UnixMilli(), resp.LastFailure.OccurredAtMs, tc.name)
	}
}
