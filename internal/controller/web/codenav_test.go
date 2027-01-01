//go:build !integration

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func navigationRequest(t *testing.T, nav CodeNavigationUsecase, operation, body string) *httptest.ResponseRecorder {
	t.Helper()
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nav)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/v1/web/code/"+operation,
		strings.NewReader(body),
	)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}

// TestNavigationSourceErrors verifies actionable responses for changed source files.
func TestNavigationSourceErrors(t *testing.T) {
	t.Parallel()
	// Arrange source admission failures.
	nav := NewMockCodeNavigationUsecase(gomock.NewController(t))
	for _, tc := range []struct {
		err    error
		status int
	}{{ErrBinaryFile, http.StatusBadRequest}, {ErrFileTooLarge, http.StatusRequestEntityTooLarge}} {
		nav.EXPECT().NavigateCode(gomock.Any(), gomock.Any()).Return(CodeNavigationResult{}, tc.err)
		// Act through the strict definition route.
		rec := navigationRequest(t, nav, "definition", `{"token":"tok","line":0,"character":0,"expected_hash":"hash"}`)
		// Assert the response identifies a client-correctable file error.
		require.Equal(t, tc.status, rec.Code)
	}
}

// TestCodeNavigation verifies both strict operations and checkout selection.
func TestCodeNavigation(t *testing.T) {
	t.Parallel()
	// Arrange an empty draft and an unavailable analysis.
	nav := NewMockCodeNavigationUsecase(gomock.NewController(t))
	nav.EXPECT().
		NavigateCode(gomock.Any(), CodeNavigationCommand{
			Target:       ReviewTarget{},
			Root:         "",
			Path:         "",
			Line:         0,
			Character:    0,
			ExpectedHash: mo.None[string](),
			References:   false,
			Token:        "tok",
			Content:      mo.Some(""),
		}).
		Return(CodeNavigationResult{
			Truncated:   false,
			Locations:   nil,
			Unavailable: true,
		}, nil)
	// Act through the grant route.
	rec := navigationRequest(t, nav, "definition", `{"token":"tok","line":0,"character":0,"content":""}`)
	// Assert the unavailable result is not a null list.
	require.Equal(t, 200, rec.Code)
	require.JSONEq(t, `{"status":"unavailable","locations":[]}`, rec.Body.String())

	// Arrange a linked worktree with a clean revision.
	nav.EXPECT().
		NavigateCode(gomock.Any(), CodeNavigationCommand{
			Token:   "",
			Content: mo.None[string](),
			Target: ReviewTarget{
				WorktreePath: mo.Some("/p"),
				TaskID:       "",
				SessionID:    mo.None[string](),
				Kind:         TargetKindProject,
				ProjectKey:   "p",
				WorktreeID:   mo.None[string](),
			},
			Root:         "/p",
			Path:         "a",
			ExpectedHash: mo.Some("hash"),
			Line:         1,
			Character:    2,
			References:   true,
		}).
		Return(CodeNavigationResult{
			Unavailable: false,
			Truncated:   true,
			Locations: []CodeNavigationLocation{{
				Line:         0,
				Character:    0,
				EndLine:      0,
				SameFile:     false,
				PreviewStart: 0,
				Before:       nil, After: nil,
				Token:        "b",
				Path:         "/b",
				DisplayPath:  "b",
				ReadOnly:     true,
				EndCharacter: 1,
				Preview:      mo.Some("x"),
			}},
		}, nil)
	// Act through the references route.
	rec = navigationRequest(
		t,
		nav,
		"references",
		`{"project_key":"p","worktree_path":"/p","root":"/p","path":"a","line":1,"character":2,"expected_hash":"hash"}`,
	)
	// Assert the grant, range, and present zero preview offset survive mapping.
	require.Equal(t, 200, rec.Code)
	require.JSONEq(
		t,
		`{"status":"ok","truncated":true,"locations":[{"token":"b","path":"/b",
"display_path":"b","read_only":true,"same_file":false,"line":0,"character":0,
"end_line":0,"end_character":1,"preview":"x","preview_start":0}]}`,
		rec.Body.String(),
	)

	// Arrange a stale session checkout revision.
	nav.EXPECT().
		NavigateCode(gomock.Any(), CodeNavigationCommand{
			Token:        "",
			Line:         0,
			Character:    0,
			Content:      mo.None[string](),
			References:   false,
			Target:       reviewTarget("t", new("s")),
			Root:         "/t",
			Path:         "a",
			ExpectedHash: mo.Some("old"),
		}).
		Return(CodeNavigationResult{}, &FileConflictError{
			Message:     "",
			CurrentHash: "new",
		})
	// Act through the task selector.
	rec = navigationRequest(
		t,
		nav,
		"definition",
		`{"task_id":"t","session_id":"s","root":"/t","path":"a","expected_hash":"old","line":0,"character":0}`,
	)
	// Assert a revision conflict is actionable.
	require.Equal(t, 409, rec.Code)
	require.Contains(t, rec.Body.String(), `"current_hash":"new"`)
}

// TestInvalidNavigation rejects ambiguous document and revision identities before lookup.
func TestInvalidNavigation(t *testing.T) {
	t.Parallel()
	// Arrange invalid selections and coordinates.
	for _, body := range []string{
		`{"token":"t","line":0,"content":""}`,
		`{"token":"t","line":-1,"character":0,"content":""}`,
		`{"token":"t","line":0,"character":0,"content":"","expected_hash":"h"}`,
		`{"token":"t","line":0,"character":0}`,
		`{"token":"t","line":0,"character":0,"content":"","root":"/"}`,
		`{"token":"x","worktree_path":"/w","line":0,"character":0,"content":""}`,
		`{"task_id":"t","worktree_id":"w","root":"/","path":"a","line":0,"character":0,"content":""}`,
		`{"task_id":"t","project_key":"p","root":"/","path":"a","line":0,"character":0,"content":""}`,
	} {
		// Act without a navigation dependency.
		rec := navigationRequest(t, nil, "definition", body)
		// Assert a binding failure.
		require.Equal(t, 400, rec.Code, body)
	}
}
