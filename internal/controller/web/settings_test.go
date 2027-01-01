//go:build !integration

package web

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// URLs shared by the settings HTTP scenarios.
const (
	globalSettingsURL  = "/api/v1/web/settings"
	projectSettingsURL = "/api/v1/web/projects/p/settings"
)

// TestSettingsRoutes verifies all six routes and preserves explicit empty string and false arms.
func TestSettingsRoutes(t *testing.T) {
	t.Parallel()
	// Arrange a registered namespace and a controller that expects typed preferences.
	uc := NewMockSettingsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil)
	global := settings.ResolvedNamespace{
		Namespace:  "test",
		Scope:      settings.ScopeGlobal,
		ProjectKey: mo.None[string](),
		Fields:     []settings.ResolvedField{},
	}
	local := settings.ResolvedNamespace{
		Namespace:  "test",
		Scope:      settings.ScopeProject,
		ProjectKey: mo.Some("p"),
		Fields: []settings.ResolvedField{
			{
				Key:      "text",
				Kind:     settings.KindString,
				Value:    settings.StringValue(""),
				Source:   settings.SourceProject,
				Explicit: true,
				InheritedValue: settings.StringValue(
					"team",
				),
				DefaultValue:         settings.StringValue("base"),
				AllowProjectOverride: true,
				AllowEmpty:           true,
			},
			{
				Key:      "flag",
				Kind:     settings.KindBool,
				Value:    settings.BoolValue(false),
				Source:   settings.SourceProject,
				Explicit: true,
				InheritedValue: settings.BoolValue(
					true,
				),
				DefaultValue:         settings.BoolValue(true),
				AllowProjectOverride: true,
				AllowEmpty:           false,
			},
		},
	}
	patch := settings.Patch{
		Values: map[string]settings.Value{"text": settings.StringValue(""), "flag": settings.BoolValue(false)},
		Reset:  []string{"another"},
	}
	const payload = `{"values":{"text":{"kind":"string","string_value":""},` +
		`"flag":{"kind":"bool","bool_value":false}},"reset":["another"]}`
	gomock.InOrder(
		uc.EXPECT().
			ListGlobal(gomock.Any(), mo.Some(settings.Namespace("test"))).
			Return([]settings.ResolvedNamespace{global}, nil),
		uc.EXPECT().UpdateGlobal(gomock.Any(), settings.Namespace("test"), patch).Return(global, nil),
		uc.EXPECT().ResetGlobal(gomock.Any(), settings.Namespace("test")).Return(global, nil),
		uc.EXPECT().
			ListProject(gomock.Any(), "p", mo.None[settings.Namespace]()).
			Return([]settings.ResolvedNamespace{local}, nil),
		uc.EXPECT().UpdateProject(gomock.Any(), "p", settings.Namespace("test"), patch).Return(local, nil),
		uc.EXPECT().ResetProject(gomock.Any(), "p", settings.Namespace("test")).Return(local, nil),
	)
	for _, req := range []struct {
		method, path, body string
		project            bool
	}{
		{http.MethodGet, globalSettingsURL + "?namespace=test", "", false},
		{http.MethodPatch, globalSettingsURL + "/test", payload, false},
		{http.MethodDelete, globalSettingsURL + "/test", "", false},
		{http.MethodGet, projectSettingsURL, "", true},
		{http.MethodPatch, projectSettingsURL + "/test", payload, true},
		{http.MethodDelete, projectSettingsURL + "/test", "", true},
	} {
		// Act through the generated route.
		response := settingsRequest(t, svc, req.method, req.path, req.body)
		// Assert scope and field shapes, including meaningful zero-valued arms.
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var namespace webapi.WebResolvedSettingsNamespace
		if req.method == http.MethodGet {
			var list webapi.WebSettingsListResponse
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
			require.Len(t, list.Namespaces, 1)
			namespace = list.Namespaces[0]
		} else {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &namespace))
		}
		require.Equal(t, "test", namespace.Namespace)
		if !req.project {
			require.Nil(t, namespace.ProjectKey)
			require.Equal(t, webapi.WebResolvedSettingsNamespaceScope("global"), namespace.Scope)
			require.NotNil(t, namespace.Fields)
			continue
		}
		require.Equal(t, webapi.WebResolvedSettingsNamespaceScope("project"), namespace.Scope)
		require.NotNil(t, namespace.ProjectKey)
		require.Equal(t, "p", *namespace.ProjectKey)
		require.Len(t, namespace.Fields, 2)
		text, flag := namespace.Fields[0], namespace.Fields[1]
		require.NotNil(t, text.Value.StringValue)
		require.Empty(t, *text.Value.StringValue)
		require.Nil(t, text.Value.BoolValue)
		require.NotNil(t, flag.Value.BoolValue)
		require.False(t, *flag.Value.BoolValue)
		require.Nil(t, flag.Value.StringValue)
		require.Equal(t, webapi.WebSettingSourceProject, flag.Source)
		require.True(t, flag.Explicit)
		require.NotNil(t, flag.InheritedValue.BoolValue)
		require.True(t, *flag.InheritedValue.BoolValue)
	}
}

// TestSettingsRejectsInvalidArms rejects incomplete or ambiguous envelopes before the use case.
func TestSettingsRejectsInvalidArms(t *testing.T) {
	t.Parallel()
	// Arrange both settings scopes and a use case that must not receive invalid values.
	uc := NewMockSettingsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil)
	for _, envelope := range []string{
		`{"kind":"string"}`, `{"kind":"string","bool_value":false}`, `{"kind":"string","string_value":"","bool_value":false}`,
		`{"kind":"bool"}`, `{"kind":"bool","string_value":""}`, `{"kind":"bool","bool_value":false,"string_value":""}`,
		`{"kind":"unknown","string_value":"x"}`, `{"kind":"bool","bool_value":null}`,
		`{"kind":"string_list"}`, `{"kind":"string_list","string_list_value":[],"bool_value":false}`,
		`{"kind":"string_list","string_list_value":[],"string_value":""}`,
		`{"kind":"bool","bool_value":false,"string_list_value":[]}`,
		`{"kind":"string","string_value":"","string_list_value":[]}`,
	} {
		for _, prefix := range []string{globalSettingsURL, projectSettingsURL} {
			// Act by sending the invalid envelope with an unrelated valid field.
			body := fmt.Sprintf(`{"values":{"bad":%s,"good":{"kind":"bool","bool_value":false}}}`, envelope)
			response := settingsRequest(t, svc, http.MethodPatch, prefix+"/test", body)
			// Assert structured validation only names the invalid field.
			require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			var detail webapi.WebSettingsValidationError
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
			require.Equal(t, webapi.ValidationFailed, detail.Code)
			require.Len(t, detail.FieldErrors, 1)
			require.Equal(t, "bad", detail.FieldErrors[0].Field)
		}
	}
}

// TestSettingsStringList preserves an explicit empty array through a settings update.
func TestSettingsStringList(t *testing.T) {
	t.Parallel()
	// Arrange list preferences whose inherited value is not empty.
	const namespace settings.Namespace = "test"
	const key = "labels"
	uc := NewMockSettingsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil)
	value := settings.StringListValue(nil)
	inherited := settings.StringListValue([]string{"inherited"})
	uc.EXPECT().UpdateGlobal(gomock.Any(), namespace, settings.Patch{
		Values: map[string]settings.Value{key: value},
		Reset:  nil,
	}).Return(settings.ResolvedNamespace{
		Namespace:  namespace,
		Scope:      settings.ScopeGlobal,
		ProjectKey: mo.None[string](),
		Fields: []settings.ResolvedField{{
			Key: key, Kind: settings.KindStringList, Value: value, Source: settings.SourceGlobal, Explicit: true,
			InheritedValue: inherited, DefaultValue: inherited, AllowProjectOverride: false, AllowEmpty: true,
		}},
	}, nil)

	// Act by overriding the inherited list with an empty list.
	response := settingsRequest(t, svc, http.MethodPatch, globalSettingsURL+"/"+string(namespace),
		`{"values":{"labels":{"kind":"string_list","string_list_value":[]}}}`)

	// Assert the active array arm is present even when empty.
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result webapi.WebResolvedSettingsNamespace
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Len(t, result.Fields, 1)
	field := result.Fields[0]
	require.Equal(t, webapi.StringList, field.Value.Kind)
	require.NotNil(t, field.Value.StringListValue)
	require.Equal(t, []string{}, *field.Value.StringListValue)
	require.Nil(t, field.Value.StringValue)
	require.Nil(t, field.Value.BoolValue)
	require.NotNil(t, field.InheritedValue.StringListValue)
	require.Equal(t, []string{"inherited"}, *field.InheritedValue.StringListValue)
}

// TestSettingsMalformedStringList verifies decoding failures use the Web error envelope.
func TestSettingsMalformedStringList(t *testing.T) {
	t.Parallel()
	// Arrange an HTTP handler without a settings dependency.
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	// Act by sending a numeric list element.
	response := settingsRequest(t, svc, http.MethodPatch, globalSettingsURL+"/test",
		`{"values":{"labels":{"kind":"string_list","string_list_value":[42]}}}`)

	// Assert the request is rejected before use-case invocation.
	require.Equal(t, http.StatusBadRequest, response.Code)
	var detail webapi.ErrorDetail
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
	require.NotEmpty(t, detail.Error)
}

// TestSettingsCodedErrors maps use-case errors to their documented route status and code.
func TestSettingsCodedErrors(t *testing.T) {
	t.Parallel()
	// Arrange typed failures on all affected routes.
	uc := NewMockSettingsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil)
	unknown := fmt.Errorf("lookup: %w", settings.ErrUnknownNamespace)
	missing := fmt.Errorf("write: %w", workspace.ErrProjectNotFound)
	deleting := fmt.Errorf("write: %w", workspace.ErrProjectDeleting)
	invalid := &settings.ValidationError{Errors: []settings.FieldError{{Field: "text", Message: "not allowed"}}}
	empty := settings.ResolvedNamespace{}
	patch := settings.Patch{}
	gomock.InOrder(
		uc.EXPECT().ListGlobal(gomock.Any(), mo.Some(settings.Namespace("bad"))).Return(nil, unknown),
		uc.EXPECT().UpdateGlobal(gomock.Any(), settings.Namespace("bad"), patch).Return(empty, unknown),
		uc.EXPECT().ResetGlobal(gomock.Any(), settings.Namespace("bad")).Return(empty, unknown),
		uc.EXPECT().ListProject(gomock.Any(), "p", mo.None[settings.Namespace]()).Return(nil, missing),
		uc.EXPECT().UpdateProject(gomock.Any(), "p", settings.Namespace("test"), patch).Return(empty, deleting),
		uc.EXPECT().ResetProject(gomock.Any(), "p", settings.Namespace("test")).Return(empty, deleting),
		uc.EXPECT().UpdateGlobal(gomock.Any(), settings.Namespace("test"), patch).Return(empty, invalid),
		uc.EXPECT().UpdateProject(gomock.Any(), "p", settings.Namespace("test"), patch).Return(empty, invalid),
	)
	for _, req := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodGet, globalSettingsURL + "?namespace=bad", "", http.StatusNotFound, "unknown_namespace"},
		{http.MethodPatch, globalSettingsURL + "/bad", `{}`, http.StatusNotFound, "unknown_namespace"},
		{http.MethodDelete, globalSettingsURL + "/bad", "", http.StatusNotFound, "unknown_namespace"},
		{http.MethodGet, projectSettingsURL, "", http.StatusNotFound, "project_not_found"},
		{http.MethodPatch, projectSettingsURL + "/test", `{}`, http.StatusConflict, "project_deleting"},
		{http.MethodDelete, projectSettingsURL + "/test", "", http.StatusConflict, "project_deleting"},
		{http.MethodPatch, globalSettingsURL + "/test", `{}`, http.StatusBadRequest, "validation_failed"},
		{http.MethodPatch, projectSettingsURL + "/test", `{}`, http.StatusBadRequest, "validation_failed"},
	} {
		// Act through the generated route that exposes the error.
		response := settingsRequest(t, svc, req.method, req.path, req.body)
		// Assert the public code and status instead of incidental error wording.
		require.Equal(t, req.status, response.Code, response.Body.String())
		if req.status == http.StatusBadRequest {
			var detail webapi.WebSettingsValidationError
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
			require.Equal(t, req.code, string(detail.Code))
			require.Len(t, detail.FieldErrors, 1)
			require.Equal(t, "text", detail.FieldErrors[0].Field)
		} else {
			var detail webapi.WebSettingsError
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
			require.Equal(t, req.code, string(detail.Code))
		}
	}
}

// settingsRequest sends a settings API request with an optional JSON body.
func settingsRequest(t *testing.T, svc *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	return rec
}
