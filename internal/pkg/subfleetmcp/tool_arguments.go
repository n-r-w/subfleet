package subfleetmcp

// omittedToolArgToken identifies the credential excluded from display arguments.
const omittedToolArgToken = "orchestrator_token"

// SanitizeToolArgs copies the JSON argument tree without any orchestrator_token fields.
func SanitizeToolArgs(args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	cleaned := make(map[string]any, len(args))
	for key, value := range args {
		if key != omittedToolArgToken {
			cleaned[key] = sanitizeToolArg(value)
		}
	}
	return cleaned
}

// sanitizeToolArg visits nested JSON objects and arrays without mutating them.
func sanitizeToolArg(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return SanitizeToolArgs(typed)
	case []any:
		if typed == nil {
			return nil
		}
		cleaned := make([]any, len(typed))
		for i, item := range typed {
			cleaned[i] = sanitizeToolArg(item)
		}
		return cleaned
	case []map[string]any:
		if typed == nil {
			return nil
		}
		cleaned := make([]map[string]any, len(typed))
		for i, item := range typed {
			cleaned[i] = SanitizeToolArgs(item)
		}
		return cleaned
	default:
		return value
	}
}
