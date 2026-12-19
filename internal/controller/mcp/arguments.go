package mcp

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// argumentSchema retains the SDK's input contract for diagnosing rejected calls only.
type argumentSchema struct {
	// schema is the same object supplied to the typed SDK handler.
	schema *jsonschema.Schema
	// names fixes the order of corrections independently of request order.
	names []string
}

// toolSchema makes inferred and explicit input contracts available before the SDK copies the tool.
func toolSchema[In any](tool *mcp.Tool) *argumentSchema {
	var schema *jsonschema.Schema
	var err error
	if tool.InputSchema == nil {
		schema, err = jsonschema.For[In](nil)
	} else {
		var raw []byte
		raw, err = json.Marshal(tool.InputSchema)
		if err == nil {
			err = json.Unmarshal(raw, &schema)
		}
	}
	// Invalid static tool definitions are registration errors, as with mcp.AddTool.
	if err != nil {
		panic(fmt.Errorf("register %s input schema: %w", tool.Name, err))
	}
	tool.InputSchema = schema
	return &argumentSchema{
		schema: schema,
		names:  slices.Sorted(maps.Keys(schema.Properties)),
	}
}

// advice explains all identifiable corrections without quoting arbitrary keys, values or SDK diagnostics.
func (a *argumentSchema) advice(tool string, raw []byte) string {
	const (
		fallback    = "For %s, supply all required arguments, match the listed types and omit extra arguments."
		noArguments = "%s takes no arguments."
		unknown     = "Remove unknown arguments. Allowed arguments: %s."
		wrongCase   = "Argument names are case-sensitive. Use %q."
		missing     = "Missing required argument %q."
	)
	var args map[string]any
	if a == nil || (len(raw) != 0 && json.Unmarshal(raw, &args) != nil) {
		return fmt.Sprintf(fallback, tool)
	}
	if len(a.names) == 0 {
		return fmt.Sprintf(noArguments, tool)
	}

	variants, extra := a.unknownNames(args)
	var corrections []string
	if extra {
		corrections = append(corrections, fmt.Sprintf(unknown, strings.Join(a.names, ", ")))
	}
	for _, name := range a.names {
		value, supplied := args[name]
		if candidates := variants[name]; len(candidates) != 0 {
			corrections = append(corrections, fmt.Sprintf(wrongCase, name))
			// Diagnose an unambiguous spelling correction without changing the actual call.
			if !supplied && len(candidates) == 1 {
				value, supplied = candidates[0], true
			}
		} else if !supplied && slices.Contains(a.schema.Required, name) {
			corrections = append(corrections, fmt.Sprintf(missing, name))
		}
		if supplied {
			if hint := fieldAdvice(name, a.schema.Properties[name], value); hint != "" {
				corrections = append(corrections, hint)
			}
		}
	}
	if len(corrections) == 0 {
		return fmt.Sprintf(fallback, tool)
	}
	return strings.Join(corrections, " ")
}

// unknownNames returns canonical names for casing mistakes and flags all other extra keys.
func (a *argumentSchema) unknownNames(args map[string]any) (map[string][]any, bool) {
	variants := make(map[string][]any)
	extra := false
	for key := range args {
		if _, ok := a.schema.Properties[key]; ok {
			continue
		}
		i := slices.IndexFunc(a.names, func(name string) bool { return strings.EqualFold(name, key) })
		if i < 0 {
			extra = true
		} else {
			name := a.names[i]
			variants[name] = append(variants[name], args[key])
		}
	}
	return variants, extra
}

// fieldAdvice uses the SDK's schema engine to isolate invalid fields rather than parsing its error text.
func fieldAdvice(name string, field *jsonschema.Schema, value any) string {
	const (
		wrongType = "Argument %q must have type %s, got %s."
		choices   = "Argument %q must be one of %s."
		minimum   = "Argument %q must be greater than %g."
		length    = "Minimum number of items for %q: %d."
		items     = "Each item in argument %q must have type %s."
	)
	resolved, err := field.Resolve(nil)
	if err != nil || resolved.Validate(value) == nil {
		return ""
	}
	actual := argumentType(value)
	var hints []string
	if field.Type != "" && field.Type != actual {
		hints = append(hints, fmt.Sprintf(wrongType, name, field.Type, actual))
	}
	array, isArray := value.([]any)
	switch {
	case len(field.Enum) != 0:
		allowed, marshalErr := json.Marshal(field.Enum)
		if marshalErr != nil {
			return ""
		}
		hints = append(hints, fmt.Sprintf(choices, name, allowed))
	case field.ExclusiveMinimum != nil:
		hints = append(hints, fmt.Sprintf(minimum, name, *field.ExclusiveMinimum))
	case isArray && field.MinItems != nil && len(array) < *field.MinItems:
		hints = append(hints, fmt.Sprintf(length, name, *field.MinItems))
	case field.Items != nil:
		hints = append(hints, fmt.Sprintf(items, name, field.Items.Type))
	}
	return strings.Join(hints, " ")
}

// argumentType reports only the JSON category of a decoded argument.
func argumentType(value any) string {
	const (
		stringType  = "string"
		numberType  = "number"
		booleanType = "boolean"
		arrayType   = "array"
		objectType  = "object"
		nullType    = "null"
	)
	switch value.(type) {
	case string:
		return stringType
	case float64:
		return numberType
	case bool:
		return booleanType
	case []any:
		return arrayType
	case map[string]any:
		return objectType
	default:
		return nullType
	}
}
