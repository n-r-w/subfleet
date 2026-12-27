package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"strconv"
	"strings"

	"github.com/samber/mo"
)

// decodeJSONObject unmarshals raw bytes into a JSON object, reporting false on failure.
func decodeJSONObject(raw []byte) (map[string]any, bool) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	return obj, true
}

// stringArg returns the string value at key, or empty string when absent or non-string.
func stringArg(args map[string]any, key string) string {
	val, ok := args[key].(string)
	if !ok {
		return ""
	}
	return val
}

// optionalStringArg returns Some(value) when key holds a string, distinguishing absent/null from empty string.
func optionalStringArg(args map[string]any, key string) mo.Option[string] {
	raw, exists := args[key]
	if !exists || raw == nil {
		return mo.None[string]()
	}
	val, ok := raw.(string)
	if !ok {
		return mo.None[string]()
	}
	return mo.Some(val)
}

// boolArg returns the boolean value at key, or false when absent or non-boolean.
func boolArg(args map[string]any, key string) bool {
	val, ok := args[key].(bool)
	return ok && val
}

// objectSliceArg returns the JSON object elements stored in the slice at key.
func objectSliceArg(args map[string]any, key string) []map[string]any {
	raw, ok := args[key].([]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, elem := range raw {
		if obj, isObj := elem.(map[string]any); isObj {
			out = append(out, obj)
		}
	}
	return out
}

// stringSliceArg extracts non-empty whitespace-normalized strings from a []string or []any at key.
func stringSliceArg(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := collapseWhitespace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if str, isStr := item.(string); isStr {
				if s := collapseWhitespace(str); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

// floatArg parses a numeric value or preserved jsontext.Value at key into a finite float64 option.
func floatArg(args map[string]any, key string) mo.Option[float64] {
	raw, ok := args[key]
	if !ok || raw == nil {
		return mo.None[float64]()
	}
	switch v := raw.(type) {
	case float64:
		return mo.Some(v)
	case float32:
		return mo.Some(float64(v))
	case int:
		return mo.Some(float64(v))
	case int64:
		return mo.Some(float64(v))
	case jsontext.Value:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return mo.None[float64]()
		}
		return mo.Some(parsed)
	default:
		return mo.None[float64]()
	}
}
