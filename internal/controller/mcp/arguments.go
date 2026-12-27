package mcp

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// Caller-scoped schema property names adjusted per connection mode.
const (
	argOrchestratorToken  = "orchestrator_token"
	argCWD                = "cwd"
	jsonSchemaIntegerType = "integer"
)

// callerShape describes which caller-scoped arguments a session can supply.
type callerShape struct {
	// delegated reports whether requests are bound to a delegated subagent session.
	delegated bool
	// managed reports whether requests are authenticated as a managed chat session.
	managed bool
	// memoryScope caps the scope selector.
	memoryScope memory.Scope
	// subagents reports whether the caller can delegate to subagents.
	subagents bool
}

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

// forCaller projects the registered schema to the arguments advertised to shape.
func (a *argumentSchema) forCaller(tool string, shape callerShape) *argumentSchema {
	if a == nil {
		return nil
	}
	projected := projectInputSchema(tool, a.schema, shape)
	if projected == a.schema {
		return a
	}
	return &argumentSchema{
		schema: projected,
		names:  slices.Sorted(maps.Keys(projected.Properties)),
	}
}

// projectCallerSchemas replaces caller-dependent tool schemas in tools/list without mutating the registry.
func projectCallerSchemas(tools []*mcp.Tool, shape callerShape) {
	for i, tool := range tools {
		registered, ok := tool.InputSchema.(*jsonschema.Schema)
		if !ok {
			continue
		}
		projected := projectInputSchema(tool.Name, registered, shape)
		if projected == registered {
			continue
		}
		listed := *tool
		listed.InputSchema = projected
		tools[i] = &listed
	}
}

// projectInputSchema removes inapplicable arguments and tightens required fields for the caller mode.
func projectInputSchema(tool string, base *jsonschema.Schema, shape callerShape) *jsonschema.Schema {
	if base == nil {
		return nil
	}
	switch tool {
	case toolMemoryRecall:
		return projectMemoryRecall(base, shape)
	case toolMemorySessions:
		if shape.memoryScope <= memory.ScopeCurrent {
			return cloneInputSchema(base, []string{argMemoryScope}, false)
		}
		schema := cloneInputSchema(base, nil, false)
		projectMemoryScope(schema, shape)
		return schema
	case toolMemoryGet, toolMemoryScan, toolMemorySketch:
		if shape.subagents {
			schema := cloneInputSchema(base, nil, false)
			schema.Properties[argMemoryTargetID].Description = memoryChildTargetDescription
			return schema
		}
	case toolInit:
		if shape.delegated || shape.managed {
			return cloneInputSchema(base, []string{argCWD}, false)
		}
	case toolActivate, toolFind:
		switch {
		case shape.delegated:
			return cloneInputSchema(base, []string{argOrchestratorToken, argCWD}, false)
		case shape.managed:
			return cloneInputSchema(base, []string{argCWD}, true)
		default:
			return cloneInputSchema(base, nil, true)
		}
	case toolInspect, toolTransition, toolExit:
		if shape.delegated {
			return cloneInputSchema(base, []string{argOrchestratorToken}, false)
		}
		return cloneInputSchema(base, nil, true)
	}
	return base
}

// projectMemoryRecall tailors the location selectors and reference guidance to the caller.
func projectMemoryRecall(base *jsonschema.Schema, shape callerShape) *jsonschema.Schema {
	scoped := shape.memoryScope > memory.ScopeCurrent
	var omit []string
	if !scoped {
		omit = []string{argMemoryScope, argMemoryExcludeCurrent}
	}
	schema := cloneInputSchema(base, omit, false)
	projectMemoryScope(schema, shape)
	schema.Properties[argMemoryTargetID].Description = memoryRecallTargetDescription(shape.subagents, scoped)
	return schema
}

// projectMemoryScope narrows the visible scope choices for the caller.
func projectMemoryScope(schema *jsonschema.Schema, shape callerShape) {
	if scope := schema.Properties[argMemoryScope]; scope != nil {
		scope.Enum = memoryScopeEnum(shape.memoryScope)
		scope.Description = memoryScopeDescription(shape.memoryScope, shape.delegated)
	}
}

// cloneInputSchema copies property schemas recursively before projecting caller-specific constraints.
func cloneInputSchema(base *jsonschema.Schema, omit []string, requireToken bool) *jsonschema.Schema {
	schema := base.CloneSchemas()
	for _, name := range omit {
		delete(schema.Properties, name)
	}
	if len(schema.Properties) == 0 {
		schema.Properties = nil
	}

	required := slices.DeleteFunc(slices.Clone(base.Required), func(name string) bool {
		return slices.Contains(omit, name)
	})
	if requireToken && !slices.Contains(required, argOrchestratorToken) {
		required = append([]string{argOrchestratorToken}, required...)
	}
	schema.Required = required
	return schema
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
		empty     = "Argument %q must not be empty."
	)
	resolved, err := field.Resolve(nil)
	if err != nil || resolved.Validate(value) == nil {
		return ""
	}
	actual := argumentType(value)
	if number, ok := value.(float64); ok && field.Type == jsonSchemaIntegerType && math.Trunc(number) == number {
		actual = jsonSchemaIntegerType
	}
	if field.Type != "" && field.Type != actual {
		return fmt.Sprintf(wrongType, name, field.Type, actual)
	}
	if len(field.Enum) != 0 {
		return enumAdvice(choices, name, field.Enum)
	}
	switch value := value.(type) {
	case []any:
		return arrayAdvice(name, field, value)
	case float64:
		return numberAdvice(name, field, value)
	case string:
		if field.MinLength != nil && utf8.RuneCountInString(value) < *field.MinLength {
			return fmt.Sprintf(empty, name)
		}
	}
	return ""
}

// arrayAdvice distinguishes empty arrays, invalid choices and wrong item types.
func arrayAdvice(name string, field *jsonschema.Schema, value []any) string {
	const (
		length      = "Minimum number of items for %q: %d."
		items       = "Each item in argument %q must have type %s."
		itemChoices = "Each item in argument %q must be one of %s."
	)
	switch {
	case field.MinItems != nil && len(value) < *field.MinItems:
		return fmt.Sprintf(length, name, *field.MinItems)
	case field.Items != nil && len(field.Items.Enum) != 0:
		return enumAdvice(itemChoices, name, field.Items.Enum)
	case field.Items != nil:
		return fmt.Sprintf(items, name, field.Items.Type)
	default:
		return ""
	}
}

// enumAdvice reports schema-owned choices, not the rejected value.
func enumAdvice(template, name string, choices []any) string {
	allowed, err := json.Marshal(choices)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(template, name, allowed)
}

// numberAdvice reports the allowed interval only if the submitted number violates it.
func numberAdvice(name string, field *jsonschema.Schema, value float64) string {
	const (
		exclusiveMinimum = "Argument %q must be greater than %g."
		minimum          = "Argument %q must be at least %g."
		maximum          = "Argument %q must be at most %g."
		between          = "Argument %q must be between %g and %g."
	)
	below := field.Minimum != nil && value < *field.Minimum
	above := field.Maximum != nil && value > *field.Maximum
	switch {
	case (below || above) && field.Minimum != nil && field.Maximum != nil:
		return fmt.Sprintf(between, name, *field.Minimum, *field.Maximum)
	case below:
		return fmt.Sprintf(minimum, name, *field.Minimum)
	case above:
		return fmt.Sprintf(maximum, name, *field.Maximum)
	case field.ExclusiveMinimum != nil && value <= *field.ExclusiveMinimum:
		return fmt.Sprintf(exclusiveMinimum, name, *field.ExclusiveMinimum)
	default:
		return ""
	}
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
