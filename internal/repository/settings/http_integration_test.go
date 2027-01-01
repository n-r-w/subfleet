//go:build integration

package settings_test

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	store "github.com/n-r-w/subfleet/internal/repository/settings"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	settingsuc "github.com/n-r-w/subfleet/internal/usecase/settings"
)

// TestSettingsHTTPCommitSignal verifies the real HTTP, validation, SQLite and workspace notification path.
func TestSettingsHTTPCommitSignal(t *testing.T) {
	t.Parallel()
	// Arrange real service components and a namespace available only in the test registry.
	db := openSettingsDB(t, t.TempDir())
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO projects(key, name, root_path, created_at_ms, updated_at_ms)
   VALUES('p', 'p', '/p', 1, 1)`)
		return err
	}))
	observations := live.New()
	spec := settings.NamespaceSpec{
		Namespace: "test",
		Fields: []settings.FieldSpec{
			{
				Key:                  "text",
				Kind:                 settings.KindString,
				Default:              settings.StringValue("default"),
				AllowProjectOverride: true,
				AllowEmpty:           true,
				MaxLength:            0,
			},
		},
	}
	uc := settingsuc.New(store.New(db), observations, []settingsuc.NamespaceRegistration{
		{Spec: spec, Validate: nil, OnChanged: nil},
	})
	handler := web.New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil)
	const url = "/api/v1/web/projects/p/settings/test"
	revision, wake := observations.WorkspaceState()

	// Act by setting an explicit empty project value.
	rec := sendSettings(
		t.Context(),
		handler,
		http.MethodPatch,
		url,
		`{"values":{"text":{"kind":"string","string_value":""}}}`,
	)
	// Assert the returned projection, durable sparse JSON and post-commit workspace invalidation agree.
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload string
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT payload_json FROM shared_settings WHERE project_key = 'p'`).
			Scan(&payload),
	)
	require.JSONEq(t, `{"text":""}`, payload)
	var resolved webapi.WebResolvedSettingsNamespace
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resolved))
	require.Len(t, resolved.Fields, 1)
	require.Equal(t, webapi.WebSettingSourceProject, resolved.Fields[0].Source)
	require.True(t, resolved.Fields[0].Explicit)
	select {
	case <-wake:
	default:
		t.Fatal("committed settings did not invalidate workspace state")
	}
	next, invalidWake := observations.WorkspaceState()
	require.Equal(t, revision+1, next)

	// Act with a mixed valid/invalid patch against the same namespace.
	rec = sendSettings(t.Context(), handler, http.MethodPatch, url,
		`{"values":{"text":{"kind":"string","string_value":"new"},"missing":{"kind":"bool","bool_value":false}}}`)
	// Assert no partial write or invalidation occurred.
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	var invalid webapi.WebSettingsValidationError
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &invalid))
	require.Equal(t, webapi.ValidationFailed, invalid.Code)
	require.Len(t, invalid.FieldErrors, 1)
	require.Equal(t, "missing", invalid.FieldErrors[0].Field)
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT payload_json FROM shared_settings WHERE project_key = 'p'`).
			Scan(&payload),
	)
	require.JSONEq(t, `{"text":""}`, payload)
	select {
	case <-invalidWake:
		t.Fatal("rejected settings invalidated workspace state")
	default:
	}

	// Act by resetting the namespace via the public handler.
	rec = sendSettings(t.Context(), handler, http.MethodDelete, url, "")
	// Assert inheritance is restored and no empty row survives.
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resolved))
	require.Len(t, resolved.Fields, 1)
	require.Equal(t, webapi.WebSettingSourceDefault, resolved.Fields[0].Source)
	require.False(t, resolved.Fields[0].Explicit)
	require.ErrorIs(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT payload_json FROM shared_settings WHERE project_key = 'p'`).
			Scan(&payload),
		sql.ErrNoRows,
	)
}

// sendSettings delivers a request in-process through the real generated HTTP router.
func sendSettings(ctx context.Context, handler http.Handler, method, url, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
