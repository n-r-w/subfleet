package transcript

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"strconv"
	"strings"

	"github.com/samber/mo"
)

func decodeJSONObject(raw []byte) (map[string]any, bool) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	return obj, true
}

func stringArg(args map[string]any, key string) string {
	val, ok := args[key].(string)
	if !ok {
		return ""
	}
	return val
}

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

func boolArg(args map[string]any, key string) bool {
	val, ok := args[key].(bool)
	return ok && val
}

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
