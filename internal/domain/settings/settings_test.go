//go:build !integration

package settings

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// testSpec describes editable text, an overridable flag, and global-only text.
func testSpec() NamespaceSpec {
	return NamespaceSpec{
		Namespace: "test",
		Fields: []FieldSpec{
			{
				Key:                  "text",
				Kind:                 KindString,
				Default:              StringValue("base"),
				AllowProjectOverride: true,
				AllowEmpty:           true,
				MaxLength:            4,
			},
			{
				Key:                  "flag",
				Kind:                 KindBool,
				Default:              BoolValue(true),
				AllowProjectOverride: true,
				AllowEmpty:           false,
				MaxLength:            0,
			},
			{
				Key:                  "mode",
				Kind:                 KindString,
				Default:              StringValue("safe"),
				AllowProjectOverride: false,
				AllowEmpty:           false,
				MaxLength:            0,
			},
		},
	}
}

// TestResolveNamespace preserves explicit zero values and exposes their inherited values.
func TestResolveNamespace(t *testing.T) {
	t.Parallel()
	// Arrange independent global and project values, including an old disallowed override.
	spec := testSpec()
	global := map[string]Value{"text": StringValue("team"), "mode": StringValue("fast")}
	project := map[string]Value{"text": StringValue(""), "flag": BoolValue(false), "mode": StringValue("old")}
	key := mo.Some("project")
	// Act at both scopes.
	local := ResolveNamespace(spec, ScopeProject, key, global, project)
	shared := ResolveNamespace(spec, ScopeGlobal, mo.None[string](), global, project)
	// Assert provenance, explicitness and fallback references at each scope.
	require.Equal(t, key, local.ProjectKey)
	text, ok := local.Field("text")
	require.True(t, ok)
	require.Equal(t, ResolvedField{
		Key:                  "text",
		Kind:                 KindString,
		Value:                StringValue(""),
		Source:               SourceProject,
		Explicit:             true,
		InheritedValue:       StringValue("team"),
		DefaultValue:         StringValue("base"),
		AllowProjectOverride: true,
		AllowEmpty:           true,
	}, text)
	flag, ok := local.Bool("flag")
	require.True(t, ok)
	require.False(t, flag)
	mode, ok := local.Field("mode")
	require.True(t, ok)
	require.False(t, mode.Explicit)
	require.Equal(t, SourceGlobal, mode.Source)
	isFast := StringValue("fast") == mode.Value
	require.True(t, isFast, "resolved mode: %+v", mode.Value)
	sharedText, ok := shared.String("text")
	require.True(t, ok)
	require.Equal(t, "team", sharedText)
	sharedFlag, ok := shared.Field("flag")
	require.True(t, ok)
	require.Equal(t, SourceDefault, sharedFlag.Source)
	require.False(t, sharedFlag.Explicit)
	_, ok = local.String("flag")
	require.False(t, ok)
	_, ok = local.Bool("absent")
	require.False(t, ok)
	sameZeroValue := BoolValue(false) == StringValue("")
	require.False(t, sameZeroValue, "canonical zero values of different kinds must be distinct")
}

// TestValidatePatch rejects invalid fields and accepts meaningful zero values.
func TestValidatePatch(t *testing.T) {
	t.Parallel()
	// Arrange valid values and a range of independently invalid patches.
	spec := testSpec()
	cases := []struct {
		name   string
		scope  Scope
		patch  Patch
		fields []string
	}{
		{"zero values", ScopeProject, Patch{
			Values: map[string]Value{"text": StringValue(""), "flag": BoolValue(false)},
			Reset:  nil,
		}, nil},
		{"unknown", ScopeGlobal, Patch{
			Values: map[string]Value{"future": StringValue("x")},
			Reset:  []string{"missing"},
		}, []string{"future", "missing"}},
		{"overlap", ScopeProject, Patch{
			Values: map[string]Value{"flag": BoolValue(false)},
			Reset:  []string{"flag"},
		}, []string{"flag"}},
		{"project set", ScopeProject, Patch{
			Values: map[string]Value{"mode": StringValue("x")},
			Reset:  nil,
		}, []string{"mode"}},
		{"project reset", ScopeProject, Patch{
			Values: nil,
			Reset:  []string{"mode"},
		}, []string{"mode"}},
		{"empty forbidden", ScopeGlobal, Patch{
			Values: map[string]Value{"mode": StringValue("")},
			Reset:  nil,
		}, []string{"mode"}},
		{"wrong kind and too long", ScopeProject, Patch{
			Values: map[string]Value{"text": StringValue("12345"), "flag": StringValue("false")},
			Reset:  nil,
		}, []string{"text", "flag"}},
		{"length in characters", ScopeGlobal, Patch{
			Values: map[string]Value{"text": StringValue("абвг")},
			Reset:  nil,
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act by validating the whole patch in one call.
			errs := ValidatePatch(spec, tc.scope, tc.patch)
			// Assert each rejected field has a diagnostic and no valid field is rejected.
			var fields []string
			for _, err := range errs {
				fields = append(fields, err.Field)
				require.NotEmpty(t, err.Message)
			}
			require.ElementsMatch(t, tc.fields, fields)
		})
	}
}
