//go:build !integration

package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestListProjectNamespaces resolves independent namespaces and project keys through one registry.
func TestListProjectNamespaces(t *testing.T) {
	t.Parallel()
	// Arrange one project override and two namespaces of different field types.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	flagSpec, textSpec := settingSpecs()
	service := New(store, NewMockLiveNotifier(ctrl), []NamespaceRegistration{
		{Spec: textSpec, Validate: nil, OnChanged: nil},
		{Spec: flagSpec, Validate: nil, OnChanged: nil},
	})
	store.EXPECT().ProjectExists(t.Context(), "a").Return(true, nil)
	store.EXPECT().
		Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
		Return(map[string]settings.Value{"text": settings.StringValue("team")}, nil)
	store.EXPECT().
		Get(t.Context(), settings.ScopeProject, "a", settings.Namespace("draft"), draftKinds()).
		Return(map[string]settings.Value{"text": settings.StringValue("")}, nil)
	store.EXPECT().
		Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("switches"), switchKinds()).
		Return(map[string]settings.Value{"enabled": settings.BoolValue(false)}, nil)
	store.EXPECT().
		Get(t.Context(), settings.ScopeProject, "a", settings.Namespace("switches"), switchKinds()).
		Return(nil, nil)
	// Act by listing the project settings through the same generic port for both namespaces.
	namespaces, err := service.ListProject(t.Context(), "a", mo.None[settings.Namespace]())
	// Assert the project text override and the inherited explicit global false stay independent.
	require.NoError(t, err)
	require.Len(t, namespaces, 2)
	require.Equal(t, settings.Namespace("draft"), namespaces[0].Namespace)
	require.Equal(t, settings.Namespace("switches"), namespaces[1].Namespace)
	text, ok := namespaces[0].Field("text")
	require.True(t, ok)
	require.Equal(t, settings.SourceProject, text.Source)
	require.Equal(t, settings.StringValue(""), text.Value)
	require.Equal(t, settings.StringValue("team"), text.InheritedValue)
	flag, ok := namespaces[1].Field("enabled")
	require.True(t, ok)
	require.Equal(t, settings.SourceGlobal, flag.Source)
	require.Equal(t, settings.BoolValue(false), flag.Value)
	require.False(t, flag.Explicit)

	// Act through the feature resolver for a checkout with no stored project overrides.
	store.EXPECT().
		Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
		Return(map[string]settings.Value{"text": settings.StringValue("team")}, nil)
	store.EXPECT().
		Get(t.Context(), settings.ScopeProject, "not-registered", settings.Namespace("draft"), draftKinds()).
		Return(nil, nil)
	fallback, err := service.Resolve(t.Context(), "draft", mo.Some("not-registered"))
	// Assert the feature still receives inherited settings.
	require.NoError(t, err)
	field, ok := fallback.Field("text")
	require.True(t, ok)
	require.Equal(t, settings.SourceGlobal, field.Source)
}

// TestSettingsPatchAndReset validates candidates and allows whole-namespace reset as an escape hatch.
func TestSettingsPatchAndReset(t *testing.T) {
	t.Parallel()
	// Arrange a registry whose validator rejects restoring the default via PATCH.
	ctrl := gomock.NewController(t)
	store, live := NewMockStore(ctrl), NewMockLiveNotifier(ctrl)
	spec, _ := settingSpecs()
	validated := 0
	service := New(store, live, []NamespaceRegistration{{Spec: spec, Validate: func(
		ctx context.Context, scope settings.Scope, effective, explicit map[string]settings.Value,
	) []settings.FieldError {
		require.Equal(t, t.Context(), ctx)
		require.Equal(t, settings.ScopeProject, scope)
		validated++
		if validated == 2 {
			require.Equal(t, settings.BoolValue(true), effective["enabled"])
			return []settings.FieldError{{Field: "enabled", Message: "feature requires disabling"}}
		}
		require.Equal(t, settings.BoolValue(false), effective["enabled"])
		require.Equal(t, settings.BoolValue(false), explicit["enabled"])
		return nil
	}, OnChanged: nil}})
	readGlobal := func() *gomock.Call {
		return store.EXPECT().
			Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("switches"), switchKinds()).
			Return(nil, nil)
	}
	readProject := func(values map[string]settings.Value) *gomock.Call {
		return store.EXPECT().
			Get(t.Context(), settings.ScopeProject, "a", settings.Namespace("switches"), switchKinds()).
			Return(values, nil)
	}
	explicit := map[string]settings.Value{"enabled": settings.BoolValue(false)}
	expectMutation := func(set map[string]settings.Value, reset []string) *gomock.Call {
		return store.EXPECT().
			ApplyPatch(t.Context(), gomock.Any()).
			DoAndReturn(func(_ context.Context, m PatchMutation) error {
				require.Equal(t, settings.ScopeProject, m.Scope)
				require.Equal(t, "a", m.ProjectKey)
				require.Equal(t, settings.Namespace("switches"), m.Namespace)
				require.Equal(t, set, m.Set)
				require.ElementsMatch(t, reset, m.Reset)
				require.Positive(t, m.UpdatedAtMs)
				return nil
			})
	}

	// Act by explicitly disabling the project feature.
	gomock.InOrder(
		readGlobal(),
		readProject(nil),
		expectMutation(explicit, nil),
		readGlobal(),
		readProject(explicit),
		live.EXPECT().NotifyWorkspaceChanged(),
	)
	updated, err := service.UpdateProject(t.Context(), "a", "switches", settings.Patch{
		Values: explicit,
		Reset:  nil,
	})
	// Assert the override is explicit and written before notifying.
	require.NoError(t, err)
	field, ok := updated.Field("enabled")
	require.True(t, ok)
	require.True(t, field.Explicit)
	require.Equal(t, settings.BoolValue(false), field.Value)

	// Act with a field reset that would fail contextual validation.
	gomock.InOrder(readGlobal(), readProject(explicit))
	_, err = service.UpdateProject(t.Context(), "a", "switches", settings.Patch{
		Values: nil,
		Reset:  []string{"enabled"},
	})
	// Assert it is rejected before write or notification; the original read map was not changed.
	var validation *settings.ValidationError
	require.ErrorAs(t, err, &validation)
	require.Equal(t, "enabled", validation.Errors[0].Field)
	require.Equal(t, settings.BoolValue(false), explicit["enabled"])
	require.Equal(t, 2, validated)

	// Act twice with namespace reset, which bypasses contextual validation.
	for range 2 {
		gomock.InOrder(
			expectMutation(nil, []string{"enabled", "banner"}),
			readGlobal(),
			readProject(nil),
			live.EXPECT().NotifyWorkspaceChanged(),
		)
		resolved, resetErr := service.ResetProject(t.Context(), "a", "switches")
		// Assert both resets return identical built-in effective settings.
		require.NoError(t, resetErr)
		enabled, found := resolved.Field("enabled")
		require.True(t, found)
		require.Equal(t, settings.SourceDefault, enabled.Source)
		require.Equal(t, settings.BoolValue(true), enabled.Value)
		require.False(t, enabled.Explicit)
		require.Equal(t, 2, validated)
	}
}

// TestSettingsRejectsInvalidWrites checks schema and project errors without notifications.
func TestSettingsRejectsInvalidWrites(t *testing.T) {
	t.Parallel()
	// Arrange a registry and store that must not be touched on schema errors.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	spec, _ := settingSpecs()
	service := New(
		store,
		NewMockLiveNotifier(ctrl),
		[]NamespaceRegistration{{Spec: spec, Validate: nil, OnChanged: nil}},
	)
	// Act with unknown namespaces and a disallowed project field.
	_, unknown := service.UpdateGlobal(t.Context(), "unknown", settings.Patch{})
	_, invalid := service.UpdateProject(t.Context(), "a", "switches", settings.Patch{
		Values: map[string]settings.Value{"banner": settings.StringValue("no"), "enabled": settings.BoolValue(false)},
		Reset:  nil,
	})
	// Assert failures are typed and do not reach the store.
	require.ErrorIs(t, unknown, settings.ErrUnknownNamespace)
	var validation *settings.ValidationError
	require.ErrorAs(t, invalid, &validation)
	require.Len(t, validation.Errors, 1)
	require.Equal(t, "banner", validation.Errors[0].Field)

	// Act on unknown and deleting projects, and simulate an unrelated failed commit.
	store.EXPECT().ProjectExists(t.Context(), "missing").Return(false, nil)
	_, err := service.ListProject(t.Context(), "missing", mo.None[settings.Namespace]())
	// Assert missing projects are not treated as empty namespaces on the operator API.
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
	failure := errors.New("commit failed")
	for _, want := range []error{workspace.ErrProjectNotFound, workspace.ErrProjectDeleting, failure} {
		store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(want)
		_, err = service.ResetProject(t.Context(), "a", "switches")
		// Assert transactional errors survive without a read or notification after failure.
		require.ErrorIs(t, err, want)
	}
}

// TestGlobalSettingsUpdateAndReset verifies the values returned by committed global mutations.
func TestGlobalSettingsUpdateAndReset(t *testing.T) {
	t.Parallel()
	// Arrange a mutable global string field.
	ctrl := gomock.NewController(t)
	store, live := NewMockStore(ctrl), NewMockLiveNotifier(ctrl)
	_, spec := settingSpecs()
	service := New(store, live, []NamespaceRegistration{{Spec: spec, Validate: nil, OnChanged: nil}})
	overrides := map[string]settings.Value{"text": settings.StringValue("team")}
	gomock.InOrder(
		store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(nil),
		store.EXPECT().
			Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
			Return(overrides, nil),
		live.EXPECT().NotifyWorkspaceChanged(),
	)
	// Act by setting a global string.
	result, err := service.UpdateGlobal(t.Context(), "draft", settings.Patch{
		Values: overrides,
		Reset:  nil,
	})
	// Assert it resolves as explicit at global scope.
	require.NoError(t, err)
	field, ok := result.Field("text")
	require.True(t, ok)
	require.True(t, field.Explicit)
	require.Equal(t, settings.SourceGlobal, field.Source)

	// Act by clearing the global namespace.
	gomock.InOrder(
		store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(nil),
		store.EXPECT().
			Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
			Return(nil, nil),
		live.EXPECT().NotifyWorkspaceChanged(),
	)
	result, err = service.ResetGlobal(t.Context(), "draft")
	// Assert the built-in value is restored.
	require.NoError(t, err)
	field, ok = result.Field("text")
	require.True(t, ok)
	require.Equal(t, settings.SourceDefault, field.Source)
	require.Equal(t, settings.StringValue("base"), field.Value)
}

// TestSettingsOnChangedHook checks post-commit firing for patch, reset, and re-read failure, and silence on errors.
func TestSettingsOnChangedHook(t *testing.T) {
	t.Parallel()
	// Arrange two namespaces both registering OnChanged hooks: "switches" guards against cross-namespace broadcast,
	// while "draft" records scopes for committed mutations.
	ctrl := gomock.NewController(t)
	store, live := NewMockStore(ctrl), NewMockLiveNotifier(ctrl)
	flagSpec, textSpec := settingSpecs()
	var events []mo.Option[string]
	service := New(store, live, []NamespaceRegistration{
		{
			Spec:     flagSpec,
			Validate: nil,
			OnChanged: func(_ context.Context, _ mo.Option[string]) {
				t.Fatal("unrelated namespace hook must not fire")
			},
		},
		{
			Spec:     textSpec,
			Validate: nil,
			OnChanged: func(_ context.Context, key mo.Option[string]) {
				events = append(events, key)
			},
		},
	})

	// Act by rejecting a schema-invalid patch and a failed store write on "draft".
	_, err := service.UpdateGlobal(t.Context(), "draft", settings.Patch{
		Values: map[string]settings.Value{"unknown": settings.StringValue("x")},
		Reset:  nil,
	})
	require.Error(t, err)
	store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(errors.New("disk full"))
	_, err = service.UpdateGlobal(t.Context(), "draft", settings.Patch{
		Values: map[string]settings.Value{"text": settings.StringValue("v1")},
		Reset:  nil,
	})
	require.Error(t, err)
	require.Empty(t, events)

	// Act by committing a global PATCH and a project DELETE with re-read failure on "draft".
	gomock.InOrder(
		store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(nil),
		store.EXPECT().
			Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
			Return(map[string]settings.Value{"text": settings.StringValue("v2")}, nil),
		live.EXPECT().NotifyWorkspaceChanged(),
	)
	_, err = service.UpdateGlobal(t.Context(), "draft", settings.Patch{
		Values: map[string]settings.Value{"text": settings.StringValue("v2")},
		Reset:  nil,
	})
	require.NoError(t, err)

	readErr := errors.New("read failed after commit")
	gomock.InOrder(
		store.EXPECT().ApplyPatch(t.Context(), gomock.Any()).Return(nil),
		store.EXPECT().
			Get(t.Context(), settings.ScopeGlobal, "", settings.Namespace("draft"), draftKinds()).
			Return(nil, readErr),
		live.EXPECT().NotifyWorkspaceChanged(),
	)
	_, err = service.ResetProject(t.Context(), "proj-1", "draft")
	require.ErrorIs(t, err, readErr)

	// Assert OnChanged fired for both committed mutations on "draft" with the mutated scope.
	require.Equal(t, []mo.Option[string]{mo.None[string](), mo.Some("proj-1")}, events)
}

// settingSpecs describes two unrelated test namespaces with no feature dependencies.
func settingSpecs() (settings.NamespaceSpec, settings.NamespaceSpec) {
	switches := settings.NamespaceSpec{
		Namespace: "switches",
		Fields: []settings.FieldSpec{
			{
				Key:                  "enabled",
				Kind:                 settings.KindBool,
				Default:              settings.BoolValue(true),
				AllowProjectOverride: true,
				AllowEmpty:           false,
				MaxLength:            0,
			},
			{
				Key:                  "banner",
				Kind:                 settings.KindString,
				Default:              settings.StringValue("on"),
				AllowProjectOverride: false,
				AllowEmpty:           true,
				MaxLength:            0,
			},
		},
	}
	draft := settings.NamespaceSpec{
		Namespace: "draft",
		Fields: []settings.FieldSpec{
			{
				Key:                  "text",
				Kind:                 settings.KindString,
				Default:              settings.StringValue("base"),
				AllowProjectOverride: true,
				AllowEmpty:           true,
				MaxLength:            0,
			},
		},
	}
	return switches, draft
}

// draftKinds identifies the storage fields for the draft namespace.
func draftKinds() map[string]settings.ValueKind {
	return map[string]settings.ValueKind{"text": settings.KindString}
}

// switchKinds identifies the storage fields for the switches namespace.
func switchKinds() map[string]settings.ValueKind {
	return map[string]settings.ValueKind{"enabled": settings.KindBool, "banner": settings.KindString}
}
