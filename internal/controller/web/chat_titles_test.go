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

// TestGetChatTitleStatusMapsBackendsTemplateAndFailure checks HTTP projection of backends, template, and last failure.
func TestGetChatTitleStatusMapsBackendsTemplateAndFailure(t *testing.T) {
	t.Parallel()
	// Arrange a status response with display diagnostics, raw fallback, template segments, and absent failure.
	ctrl := gomock.NewController(t)
	uc := NewMockChatTitleUsecase(ctrl)
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil)
	tpl := domainchattitle.Template{
		BeforeInstructions:      "before <project name>\n\n",
		AfterInstructions:       "\n\n---\nafter",
		EmptyInstructionsPrompt: "before <project name>\n\nempty",
		ProjectPlaceholder:      "<project name>",
	}
	uc.EXPECT().ChatTitleStatus(gomock.Any()).Return(ChatTitleStatus{
		Backends: []domaintextgen.Backend{
			{
				Name:              "pi-fast",
				Available:         true,
				Diagnostic:        mo.None[string](),
				DisplayDiagnostic: mo.None[string](),
			},
			{
				Name:              "missing-codex",
				Available:         false,
				Diagnostic:        mo.Some(`find executable "/opt/codex": no such file or directory`),
				DisplayDiagnostic: mo.Some("Executable not found: /opt/codex"),
			},
			{
				Name:              "agy",
				Available:         false,
				Diagnostic:        mo.Some("unsupported CLI version 0.1.0"),
				DisplayDiagnostic: mo.None[string](),
			},
		},
		PromptTemplate: tpl,
		LastFailure:    mo.None[domainchattitle.Failure](),
	})

	// Act by requesting GET /api/v1/web/chat-titles/status without a failure.
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, chatTitleStatusURL, http.NoBody))

	// Assert 200 JSON projects display diagnostics with raw fallback, template segments, and absent last_failure.
	require.Equal(t, http.StatusOK, rec.Code)
	var body webapi.WebChatTitleStatusResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Backends, 3)
	require.Equal(t, "pi-fast", body.Backends[0].Name)
	require.True(t, body.Backends[0].Available)
	require.Nil(t, body.Backends[0].Diagnostic)
	require.Equal(t, "missing-codex", body.Backends[1].Name)
	require.False(t, body.Backends[1].Available)
	require.Equal(t, new("Executable not found: /opt/codex"), body.Backends[1].Diagnostic)
	require.Equal(t, "agy", body.Backends[2].Name)
	require.False(t, body.Backends[2].Available)
	require.Equal(t, new("unsupported CLI version 0.1.0"), body.Backends[2].Diagnostic)
	require.Equal(t, tpl.BeforeInstructions, body.PromptTemplate.BeforeInstructions)
	require.Equal(t, tpl.AfterInstructions, body.PromptTemplate.AfterInstructions)
	require.Equal(t, tpl.EmptyInstructionsPrompt, body.PromptTemplate.EmptyInstructionsPrompt)
	require.Equal(t, tpl.ProjectPlaceholder, body.PromptTemplate.ProjectPlaceholder)
	require.Nil(t, body.LastFailure)

	// Arrange a present failure with backend attribution and timestamp.
	at := time.Date(2026, 9, 1, 12, 30, 0, 0, time.UTC)
	uc.EXPECT().ChatTitleStatus(gomock.Any()).Return(ChatTitleStatus{
		Backends:       nil,
		PromptTemplate: tpl,
		LastFailure: mo.Some(domainchattitle.Failure{
			Kind:       domainchattitle.FailureCommand,
			Backend:    mo.Some("codex"),
			Detail:     "HTTP 401 unauthorized: invalid API key",
			Timeout:    0,
			OccurredAt: at,
		}),
	})

	// Act by requesting GET /api/v1/web/chat-titles/status with an active failure.
	rec = httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, chatTitleStatusURL, http.NoBody))

	// Assert formatted failure message, backend attribution, and millisecond timestamp map cleanly.
	require.Equal(t, http.StatusOK, rec.Code)
	var withFailure webapi.WebChatTitleStatusResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &withFailure))
	require.NotNil(t, withFailure.LastFailure)
	require.Equal(t, new("codex"), withFailure.LastFailure.Backend)
	require.Equal(
		t,
		"Chat title generation failed: HTTP 401 unauthorized: invalid API key",
		withFailure.LastFailure.Error,
	)
	require.Equal(t, at.UnixMilli(), withFailure.LastFailure.OccurredAtMs)
}

// TestFormatChatTitleFailure checks plain-language translation and verbatim detail preservation for every failure kind.
func TestFormatChatTitleFailure(t *testing.T) {
	t.Parallel()
	// Arrange failure classifications spanning no-backend, timeouts, empty output, command, and unknown kinds.
	at := time.Date(2026, 9, 1, 12, 30, 0, 0, time.UTC)
	cases := []struct {
		name    string
		failure domainchattitle.Failure
		want    string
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
			want: "No eligible text-generation backend is available.",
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
			want: `No eligible text-generation backend is available: text generation backend "codex" is unavailable`,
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
			want: "Chat title generation timed out after 45s",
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
			want: "Chat title generation timed out after 45s: upstream rate limit: retry later",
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
			want: "Chat title generation timed out",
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
			want: "Chat title generation timed out: waiting for auth",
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
			want: "Title generator returned an empty title.",
		},
		{
			name: "command failure without detail",
			failure: domainchattitle.Failure{
				Kind:       domainchattitle.FailureCommand,
				Backend:    mo.Some("codex"),
				Detail:     "",
				Timeout:    0,
				OccurredAt: at,
			},
			want: "Chat title generation failed.",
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
			want: "Chat title generation failed: HTTP 401 unauthorized: invalid API key",
		},
	}

	for _, tc := range cases {
		// Act and assert formatted message for each classification.
		require.Equal(t, tc.want, formatChatTitleFailure(tc.failure), tc.name)
	}
}
