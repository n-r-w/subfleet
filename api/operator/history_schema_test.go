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
	require.Equal(t, "int64", record.Properties["seq"].Format)
	require.Equal(t, "object", record.Properties["payload"].Type)
}
