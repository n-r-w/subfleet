//go:build !integration

package settings

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestStringListOwnership verifies mutation of inputs and read results cannot change the preference.
func TestStringListOwnership(t *testing.T) {
	t.Parallel()
	// Arrange a namespace with a default list.
	const key = "labels"
	input := []string{"original"}
	value := StringListValue(input)
	spec := NamespaceSpec{
		Namespace: "example",
		Fields: []FieldSpec{{
			Key: key, Kind: KindStringList, Default: value, AllowProjectOverride: false, AllowEmpty: true, MaxLength: 0,
		}},
	}
	resolved := ResolveNamespace(spec, ScopeGlobal, mo.None[string](), nil, nil)

	// Act by changing both the constructor input and an accessor result.
	input[0] = "input changed"
	read := resolved.StringList(key)
	require.Len(t, read, 1)
	read[0] = "output changed"

	// Assert the resolved value is intact and a nil constructor input denotes an explicit empty list.
	require.Equal(t, []string{"original"}, resolved.StringList(key))
	require.Nil(t, resolved.StringList("missing"))
	require.Equal(t, []string{}, StringListValue(nil).StringList)
}

// TestValidateStringList checks list emptiness and per-item character limits.
func TestValidateStringList(t *testing.T) {
	t.Parallel()
	// Arrange a list field and independently valid or invalid overrides.
	const key = "labels"
	for _, tc := range []struct {
		value      Value
		allowEmpty bool
		want       string
	}{
		{StringListValue(nil), false, emptyField},
		{StringListValue(nil), true, ""},
		{StringListValue([]string{"a", "аб"}), false, ""},
		{StringListValue([]string{"a", "abc"}), false, "value exceeds 2 characters"},
		{StringValue("a"), false, "expected a string_list value"},
	} {
		spec := NamespaceSpec{
			Namespace: "example",
			Fields: []FieldSpec{
				{
					Key:                  key,
					Kind:                 KindStringList,
					Default:              StringListValue(nil),
					AllowProjectOverride: false,
					AllowEmpty:           tc.allowEmpty,
					MaxLength:            2,
				},
			},
		}
		// Act by validating an explicit override.
		got := ValidatePatch(spec, ScopeGlobal, Patch{
			Values: map[string]Value{key: tc.value},
			Reset:  nil,
		})

		// Assert the field-level validation result.
		if tc.want == "" {
			require.Empty(t, got)
		} else {
			require.Equal(t, []FieldError{{Field: key, Message: tc.want}}, got)
		}
	}
}
