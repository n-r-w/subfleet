// Package settings defines typed preferences and scope inheritance.
package settings

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"

	"github.com/samber/mo"
)

// ErrUnknownNamespace indicates that a namespace has not been registered.
var ErrUnknownNamespace = errors.New("unknown settings namespace")

// Scope identifies the level being inspected or modified.
type Scope string

// Settings are stored separately at global and project scope.
const (
	ScopeGlobal  Scope = "global"
	ScopeProject Scope = "project"
)

// Source identifies the level supplying an effective value.
type Source string

// Effective values come from the schema or an explicit override.
const (
	SourceDefault Source = "default"
	SourceGlobal  Source = "global"
	SourceProject Source = "project"
)

// Namespace identifies a registered group of fields.
type Namespace string

// ValueKind selects the active member of a Value.
type ValueKind string

// Supported preference kinds.
const (
	KindString     ValueKind = "string"
	KindBool       ValueKind = "bool"
	KindStringList ValueKind = "string_list"
)

// Value holds one typed preference, including meaningful zero values.
type Value struct {
	// Kind identifies the active member.
	Kind ValueKind
	// String holds a string preference.
	String string
	// Bool holds a boolean preference.
	Bool bool
	// StringList holds an ordered list of strings.
	StringList []string
}

// StringValue constructs a string preference.
func StringValue(value string) Value {
	return Value{
		Kind:       KindString,
		String:     value,
		Bool:       false,
		StringList: nil,
	}
}

// BoolValue constructs a boolean preference.
func BoolValue(value bool) Value {
	return Value{
		Kind:       KindBool,
		String:     "",
		Bool:       value,
		StringList: nil,
	}
}

// StringListValue constructs an owned list preference.
func StringListValue(values []string) Value {
	if values == nil {
		values = []string{}
	}
	return Value{
		Kind:       KindStringList,
		String:     "",
		Bool:       false,
		StringList: slices.Clone(values),
	}
}

// FieldSpec defines a field's default and admissible overrides.
type FieldSpec struct {
	// Key identifies the field within its namespace.
	Key string
	// Kind specifies the expected value type.
	Kind ValueKind
	// Default is used in the absence of an override.
	Default Value
	// AllowProjectOverride permits project-specific values.
	AllowProjectOverride bool
	// AllowEmpty permits an explicit empty string or list.
	AllowEmpty bool
	// MaxLength limits characters per string, including each list element; zero means unlimited.
	MaxLength int
}

// NamespaceSpec describes the fields of a registered namespace.
type NamespaceSpec struct {
	// Namespace identifies the preference group.
	Namespace Namespace
	// Fields defines the display order and individual field rules.
	Fields []FieldSpec
}

// ResolvedField describes an effective value and its provenance.
type ResolvedField struct {
	// Key identifies the preference within its namespace.
	Key string
	// Kind specifies the expected value type.
	Kind ValueKind
	// Value is the effective preference.
	Value Value
	// Source identifies where the effective preference came from.
	Source Source
	// Explicit reports whether the requested scope supplied the value.
	Explicit bool
	// InheritedValue is what a reset at this scope would expose.
	InheritedValue Value
	// DefaultValue is the built-in preference.
	DefaultValue Value
	// AllowProjectOverride permits project-specific values.
	AllowProjectOverride bool
	// AllowEmpty permits an explicit empty string or list.
	AllowEmpty bool
}

// ResolvedNamespace holds the effective fields at one scope.
type ResolvedNamespace struct {
	// Namespace identifies the preference group.
	Namespace Namespace
	// Scope is the requested level.
	Scope Scope
	// ProjectKey is present at project scope.
	ProjectKey mo.Option[string]
	// Fields are ordered according to the namespace schema.
	Fields []ResolvedField
}

// Field looks up a resolved field by its key.
func (n ResolvedNamespace) Field(key string) (ResolvedField, bool) {
	for i := range n.Fields {
		if n.Fields[i].Key == key {
			return n.Fields[i], true
		}
	}
	return ResolvedField{}, false
}

// String retrieves a string field if present and of the expected kind.
func (n ResolvedNamespace) String(key string) (string, bool) {
	field, ok := n.Field(key)
	return field.Value.String, ok && field.Kind == KindString
}

// Bool retrieves a boolean field if present and of the expected kind.
func (n ResolvedNamespace) Bool(key string) (value, found bool) {
	field, ok := n.Field(key)
	return field.Value.Bool, ok && field.Kind == KindBool
}

// StringList retrieves an owned copy of a list field.
func (n ResolvedNamespace) StringList(key string) []string {
	field, ok := n.Field(key)
	if !ok || field.Kind != KindStringList {
		return nil
	}
	return slices.Clone(field.Value.StringList)
}

// ResolveNamespace resolves each field independently from the supplied explicit values.
func ResolveNamespace(spec NamespaceSpec, scope Scope, projectKey mo.Option[string],
	globalExplicit, projectExplicit map[string]Value,
) ResolvedNamespace {
	fields := make([]ResolvedField, 0, len(spec.Fields))
	for _, specField := range spec.Fields {
		field := ResolvedField{
			Key:                  specField.Key,
			Kind:                 specField.Kind,
			Value:                specField.Default,
			Source:               SourceDefault,
			Explicit:             false,
			InheritedValue:       specField.Default,
			DefaultValue:         specField.Default,
			AllowProjectOverride: specField.AllowProjectOverride,
			AllowEmpty:           specField.AllowEmpty,
		}
		if value, ok := globalExplicit[field.Key]; ok {
			field.Value, field.Source, field.Explicit = value, SourceGlobal, scope == ScopeGlobal
		}
		if scope == ScopeProject {
			field.InheritedValue = field.Value
			if value, ok := projectExplicit[field.Key]; ok && field.AllowProjectOverride {
				field.Value, field.Source, field.Explicit = value, SourceProject, true
			}
		}
		fields = append(fields, field)
	}
	return ResolvedNamespace{
		Namespace:  spec.Namespace,
		Scope:      scope,
		ProjectKey: projectKey,
		Fields:     fields,
	}
}

// Patch changes individual preferences at one scope.
type Patch struct {
	// Values are the new explicit preferences.
	Values map[string]Value
	// Reset removes the listed explicit preferences.
	Reset []string
}

// ValidatePatch checks a patch against the registered field rules.
func ValidatePatch(spec NamespaceSpec, scope Scope, patch Patch) []FieldError {
	fields := make(map[string]FieldSpec, len(spec.Fields))
	for _, field := range spec.Fields {
		fields[field.Key] = field
	}
	resets := make(map[string]struct{}, len(patch.Reset))
	for _, key := range patch.Reset {
		resets[key] = struct{}{}
	}
	var errs []FieldError
	for _, key := range slices.Sorted(maps.Keys(patch.Values)) {
		field, known := fields[key]
		_, reset := resets[key]
		var reason string
		switch {
		case !known:
			reason = unknownField
		case reset:
			reason = overlappingField
		case scope == ScopeProject && !field.AllowProjectOverride:
			reason = globalOnlyField
		default:
			reason = validateSetValue(field, patch.Values[key])
		}
		if reason != "" {
			errs = append(errs, FieldError{
				Field:   key,
				Message: reason,
			})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(resets)) {
		if _, set := patch.Values[key]; set {
			continue
		}
		field, known := fields[key]
		switch {
		case !known:
			errs = append(errs, FieldError{
				Field:   key,
				Message: unknownField,
			})
		case scope == ScopeProject && !field.AllowProjectOverride:
			errs = append(errs, FieldError{
				Field:   key,
				Message: globalOnlyField,
			})
		}
	}
	return errs
}

// validateSetValue checks the kind and value bounds of an explicit override.
func validateSetValue(field FieldSpec, value Value) string {
	switch {
	case value.Kind != field.Kind:
		return fmt.Sprintf(wrongKind, field.Kind)
	case value.Kind == KindString && value.String == "" && !field.AllowEmpty:
		return emptyField
	case value.Kind == KindString && field.MaxLength > 0 && utf8.RuneCountInString(value.String) > field.MaxLength:
		return fmt.Sprintf(longField, field.MaxLength)
	case value.Kind == KindStringList:
		if len(value.StringList) == 0 && !field.AllowEmpty {
			return emptyField
		}
		if field.MaxLength > 0 {
			for _, element := range value.StringList {
				if utf8.RuneCountInString(element) > field.MaxLength {
					return fmt.Sprintf(longField, field.MaxLength)
				}
			}
		}
		return ""
	default:
		return ""
	}
}

// Field validation diagnostics are returned to operators.
const (
	unknownField     = "unknown field"
	overlappingField = "field cannot be both set and reset"
	globalOnlyField  = "field cannot be overridden at project scope"
	wrongKind        = "expected a %s value"
	emptyField       = "empty value is not allowed"
	longField        = "value exceeds %d characters"
	validationFailed = "settings validation failed"
)

// FieldError explains why a particular preference was rejected.
type FieldError struct {
	// Field identifies the rejected preference.
	Field string
	// Message describes the validation failure.
	Message string
}

// ValidationError rejects an entire mutation with field-level diagnostics.
type ValidationError struct {
	// Errors contains the field-level validation failures.
	Errors []FieldError
}

// Error summarizes the rejected mutation.
func (e *ValidationError) Error() string { return validationFailed }
