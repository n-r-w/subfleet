//go:build !integration

package operator

import (
	_ "embed"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// historySpec is the emitted contract read by OpenAPI clients.
//
//go:embed openapi.yaml
var historySpec []byte

// historySchema holds the shape details needed to distinguish a raw body from a record.
type historySchema struct {
	Type       string                   `yaml:"type"`
	Format     string                   `yaml:"format"`
	Ref        string                   `yaml:"$ref"`
	Required   []string                 `yaml:"required"`
	Enum       []string                 `yaml:"enum"`
	Properties map[string]historySchema `yaml:"properties"`
}

// TestHistorySuccessSchemaSeparatesFramingFromRecords checks the machine-readable contract consumed by generators.
func TestHistorySuccessSchemaSeparatesFramingFromRecords(t *testing.T) {
	t.Parallel()
	// Arrange the response and component paths of the emitted specification.
	var contract struct {
		Paths map[string]struct {
			Get struct {
				Responses map[string]struct {
					Content map[string]struct {
						Schema historySchema `yaml:"schema"`
					} `yaml:"content"`
				} `yaml:"responses"`
			} `yaml:"get"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]historySchema `yaml:"schemas"`
		} `yaml:"components"`
	}

	// Act by reading the two representations and the separately published record schema.
	require.NoError(t, yaml.Unmarshal(historySpec, &contract))
	responses := contract.Paths["/api/v1/sessions/{id}/events"].Get.Responses
	content := responses["200"].Content
	record := contract.Components.Schemas["HistoryEvent"]

	// Assert successful bodies are raw strings and retain a separate structured event element.
	require.Len(t, content, 2)
	for _, media := range []string{"application/x-ndjson", "text/event-stream"} {
		body := content[media].Schema
		require.Equal(t, "string", body.Type, media)
		require.Equal(t, "binary", body.Format, media)
		require.Empty(t, body.Ref, media)
	}
	require.Equal(t, "object", record.Type)
	require.ElementsMatch(
		t,
		[]string{"session_id", "seq", "prompt_number", "kind", "created_at", "payload"},
		record.Required,
	)
	require.Len(t, record.Properties, 6)
	require.Equal(t, "string", record.Properties["session_id"].Type)
	for _, name := range []string{"seq", "prompt_number"} {
		require.Equal(t, "integer", record.Properties[name].Type, name)
		require.Equal(t, "int64", record.Properties[name].Format, name)
	}
	require.Equal(t, "string", record.Properties["created_at"].Type)
	require.Equal(t, "date-time", record.Properties["created_at"].Format)
	require.Equal(t, "#/components/schemas/HistoryEventKind", record.Properties["kind"].Ref)
	require.Equal(t, "#/components/schemas/HistoryPayload", record.Properties["payload"].Ref)

	// Assert the payload publishes all recorded members and allows records without any event facts.
	payload := contract.Components.Schemas["HistoryPayload"]
	require.Equal(t, "object", payload.Type)
	require.Empty(t, payload.Required)
	require.Len(t, payload.Properties, 22)
	require.Equal(t, "array", payload.Properties["nested_tools"].Type)
	require.ElementsMatch(
		t,
		[]string{"id", "name", "done", "failed"},
		contract.Components.Schemas["NestedToolObservation"].Required,
	)
	require.Equal(t, "object", payload.Properties["args"].Type)
	for _, name := range []string{
		"backend_session_id", "prompt", "text", "tool", "tool_id", "response", "detail", "pane_screen",
		"handler_id", "installed_version", "subject", "stopped_by", "tool_server", "tool_output",
	} {
		require.Equal(t, "string", payload.Properties[name].Type, name)
	}
	for _, name := range []string{"is_error", "tool_background"} {
		require.Equal(t, "boolean", payload.Properties[name].Type, name)
	}
	require.Equal(t, "#/components/schemas/HistoryOutputKind", payload.Properties["kind"].Ref)
	require.Equal(t, "#/components/schemas/HistoryOutcome", payload.Properties["outcome"].Ref)
	require.Equal(t, "#/components/schemas/Failure", payload.Properties["failure"].Ref)
	require.Equal(t, "#/components/schemas/WorkflowEvent", payload.Properties["workflow"].Ref)
	failure := contract.Components.Schemas["Failure"]
	require.Equal(t, "object", failure.Type)
	require.Len(t, failure.Properties, 4)
	require.ElementsMatch(t, []string{"code", "message", "uncertain"}, failure.Required)
	for _, name := range []string{"code", "message"} {
		require.Equal(t, "string", failure.Properties[name].Type, name)
	}
	for _, name := range []string{"uncertain", "may_have_effects"} {
		require.Equal(t, "boolean", failure.Properties[name].Type, name)
	}
	for name, values := range map[string][]string{
		"HistoryEventKind": {
			"session_created", "backend_session_bound", "input_sent", "turn_accepted", "output", "turn_finished",
			"steering_failed", "input_queued", "turn_steered", "observation_lost", "process_exit", "session_suspended",
			"submission_failed", "launch_bound", "runtime_bound", "runtime_released", "checkpoint_saved",
			"interrupt_intent", "runtime_cleanup_blocked", "runtime_release_failed", "workflow",
		},
		"WorkflowEventKind": {"initial_workflow", "activate", "transition", "replace", "exit"},
		"HistoryOutputKind": {"text", "thinking", "tool_call", "tool_result", "diagnostic"},
		"HistoryOutcome":    {"completed", "failed", "stopped"},
	} {
		enum := contract.Components.Schemas[name]
		require.Equal(t, "string", enum.Type, name)
		require.ElementsMatch(t, values, enum.Enum, name)
	}
}
