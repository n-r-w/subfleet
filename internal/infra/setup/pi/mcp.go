package pi

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"

	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

const (
	// mcpServersKey is the top-level map of MCP servers in Pi's mcp.json.
	mcpServersKey = "mcpServers"

	// jsonIndent formats generated JSON files with two-space indentation.
	jsonIndent = "  "
)

// mcpServerEntry represents the mcpServers.subfleet entry in Pi's mcp.json.
type mcpServerEntry struct {
	// Command is the executable path used to launch the MCP server.
	Command string `json:"command"`
	// Args lists command-line arguments passed to Command.
	Args []string `json:"args"`
	// Exposure controls how Pi exposes the server's tools (for example, "direct").
	Exposure string `json:"exposure"`
	// ToolExposure overrides per-tool or pattern exposures for the server.
	ToolExposure map[string]string `json:"toolExposure,omitempty"`
	// TimeoutSeconds sets Pi's per-call timeout in seconds.
	TimeoutSeconds int `json:"timeout"`
}

// PlanMCPInstall reads mcp.json and computes the updated JSON bytes setting mcpServers.<serverKey>.
func (*Store) PlanMCPInstall(path string, spec piuc.MCPServerSpec) (piuc.PlannedWrite, error) {
	doc, original, existed, err := readJSONObject(path)
	if err != nil {
		return piuc.PlannedWrite{}, err
	}
	servers := make(map[string]jsontext.Value)
	if rawServers, ok := doc[mcpServersKey]; ok && len(rawServers) > 0 {
		if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
			return piuc.PlannedWrite{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
		}
		if servers == nil {
			return piuc.PlannedWrite{}, fmt.Errorf(
				"parse %s in %s: expected JSON object, got null",
				mcpServersKey,
				path,
			)
		}
	}
	entryRaw, err := json.Marshal(mcpServerEntry{
		Command:        spec.Command,
		Args:           spec.Args,
		Exposure:       spec.Exposure,
		ToolExposure:   spec.ToolExposure,
		TimeoutSeconds: spec.TimeoutSeconds,
	}, json.Deterministic(true))
	if err != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("encode subfleet MCP entry: %w", err)
	}
	servers[spec.ServerKey] = jsontext.Value(entryRaw)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("format %s: %w", path, err)
	}
	if !existed {
		return piuc.PlannedWrite{
			Action:  setupuc.ActionCreate,
			Content: updated,
		}, nil
	}
	if bytes.Equal(original, updated) {
		return piuc.PlannedWrite{
			Action:  setupuc.ActionUnchanged,
			Content: nil,
		}, nil
	}
	return piuc.PlannedWrite{
		Action:  setupuc.ActionUpdate,
		Content: updated,
	}, nil
}

// PlanMCPUninstall reads mcp.json and computes updated bytes removing only mcpServers.<serverKey>.
func (*Store) PlanMCPUninstall(path, serverKey string) (piuc.PlannedWrite, error) {
	doc, _, existed, err := readJSONObject(path)
	if err != nil {
		return piuc.PlannedWrite{}, err
	}
	if !existed {
		return piuc.PlannedWrite{
			Action:  setupuc.ActionUnchanged,
			Content: nil,
		}, nil
	}
	rawServers, ok := doc[mcpServersKey]
	if !ok || len(rawServers) == 0 {
		return piuc.PlannedWrite{
			Action:  setupuc.ActionUnchanged,
			Content: nil,
		}, nil
	}
	servers := make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(rawServers, &servers); unmarshalErr != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("parse %s in %s: %w", mcpServersKey, path, unmarshalErr)
	}
	if servers == nil {
		return piuc.PlannedWrite{}, fmt.Errorf("parse %s in %s: expected JSON object, got null", mcpServersKey, path)
	}
	if _, present := servers[serverKey]; !present {
		return piuc.PlannedWrite{
			Action:  setupuc.ActionUnchanged,
			Content: nil,
		}, nil
	}
	delete(servers, serverKey)
	serversRaw, err := json.Marshal(servers, json.Deterministic(true))
	if err != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("encode %s: %w", mcpServersKey, err)
	}
	doc[mcpServersKey] = jsontext.Value(serversRaw)

	updated, err := marshalFormatted(doc)
	if err != nil {
		return piuc.PlannedWrite{}, fmt.Errorf("format %s: %w", path, err)
	}
	return piuc.PlannedWrite{
		Action:  setupuc.ActionUpdate,
		Content: updated,
	}, nil
}

// readJSONObject loads a top-level JSON object file, or returns an empty map when absent.
func readJSONObject(path string) (doc map[string]jsontext.Value, raw []byte, existed bool, err error) {
	//nolint:gosec // path is derived from the resolved Pi configuration directory.
	raw, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]jsontext.Value), nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return make(map[string]jsontext.Value), raw, true, nil
	}
	doc = make(map[string]jsontext.Value)
	if unmarshalErr := json.Unmarshal(raw, &doc); unmarshalErr != nil {
		return nil, nil, true, fmt.Errorf("parse JSON object in %s: %w", path, unmarshalErr)
	}
	if doc == nil {
		return nil, nil, true, fmt.Errorf("parse JSON object in %s: expected JSON object, got null", path)
	}
	return doc, raw, true, nil
}

// marshalFormatted encodes a JSON object deterministically with two-space indentation and trailing newline.
func marshalFormatted(doc map[string]jsontext.Value) ([]byte, error) {
	data, err := json.Marshal(doc, json.Deterministic(true), jsontext.WithIndent(jsonIndent))
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
