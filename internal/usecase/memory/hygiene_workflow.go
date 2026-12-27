package memory

import (
	"encoding/json/jsontext"
	"regexp"
	"strings"
)

// Workflow keys identify the protocol object or the coordinates of a run.
const (
	workflowIDKey   = "workflow_id"
	workflowRunKey  = "run_id"
	workflowRevKey  = "revision"
	orchestratorKey = "orchestrator_token"
)

// workflowJSONHint avoids parsing prose that contains no recognizable workflow metadata.
var workflowJSONHint = regexp.MustCompile(`"(?:` + workflowIDKey + `|` + orchestratorKey + `)"\s*:`)

// stripWorkflowJSON cleans embedded JSON objects without reserializing diagnostic prose.
func stripWorkflowJSON(text string) string {
	if !workflowJSONHint.MatchString(text) {
		return text
	}
	var clean strings.Builder
	var offset, copied int
	for offset < len(text) {
		start := strings.IndexByte(text[offset:], '{')
		if start < 0 {
			break
		}
		offset += start
		dec := jsontext.NewDecoder(strings.NewReader(text[offset:]))
		object, err := dec.ReadValue()
		if err != nil {
			offset++
			continue
		}
		clean.WriteString(text[copied:offset])
		offset += len(object)
		clean.WriteString(stripWorkflowObject(text[offset-len(object) : offset]))
		copied = offset
	}
	if copied == 0 {
		return text
	}
	clean.WriteString(text[copied:])
	return clean.String()
}

// workflowJSONField locates a possible coordinate or nested value in the source object.
type workflowJSONField struct {
	start      int  // Offset of the key's opening quote.
	valueStart int  // Offset of the value's first byte.
	end        int  // Offset immediately following the value.
	coordinate bool // Whether this is a run coordinate in a recognized workflow object.
}

// stripWorkflowObject recognizes coordinates from sibling keys, not from arbitrary revision fields.
func stripWorkflowObject(object string) string {
	dec := jsontext.NewDecoder(strings.NewReader(object))
	if _, err := dec.ReadToken(); err != nil {
		return object
	}
	var fields []workflowJSONField
	var workflow bool
	for dec.PeekKind() == '"' {
		before := int(dec.InputOffset())
		key, err := dec.ReadToken()
		if err != nil {
			return object
		}
		name := key.String()
		start := before + strings.IndexByte(object[before:int(dec.InputOffset())], '"')
		value, err := dec.ReadValue()
		if err != nil {
			return object
		}
		end := int(dec.InputOffset())
		coordinate := name == workflowRunKey || name == workflowRevKey
		workflow = workflow || name == workflowIDKey || name == orchestratorKey
		if coordinate || value.Kind() == '{' || value.Kind() == '[' {
			fields = append(fields, workflowJSONField{
				start:      start,
				valueStart: end - len(value),
				end:        end,
				coordinate: coordinate,
			})
		}
	}
	return rewriteWorkflowFields(object, fields, workflow)
}

// rewriteWorkflowFields redacts recognized coordinates while preserving unrelated source text.
func rewriteWorkflowFields(object string, fields []workflowJSONField, workflow bool) string {
	var clean strings.Builder
	copied := 0
	for _, field := range fields {
		if field.coordinate && workflow {
			clean.WriteString(object[copied:field.start])
			clean.WriteString(protocolOmitted)
		} else {
			value := object[field.valueStart:field.end]
			result := stripWorkflowJSON(value)
			if value == result {
				continue
			}
			clean.WriteString(object[copied:field.valueStart])
			clean.WriteString(result)
		}
		copied = field.end
	}
	if copied == 0 {
		return object
	}
	clean.WriteString(object[copied:])
	return clean.String()
}
