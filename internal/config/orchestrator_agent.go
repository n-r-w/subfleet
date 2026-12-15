package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
)

const (
	// defaultOrchestratorAgentName is the default orchestrator agent name managed by setup.
	defaultOrchestratorAgentName = "subfleet"

	// defaultOrchestratorAgentDescription is the default description for the managed orchestrator agent.
	defaultOrchestratorAgentDescription = "Subfleet orchestrator agent."

	orchestratorAgentNameKey          = "agent_name"
	orchestratorDescriptionKey        = "description"
	orchestratorToolsKey              = "tools"
	orchestratorInstructionsKey       = "instructions"
	orchestratorInstructionsFileKey   = "instructions_file"
	orchestratorInstructionsSeparator = "\n\n"
)

// OrchestratorAgent holds the optional orchestrator agent definition settings from config.yaml.
type OrchestratorAgent struct {
	AgentName        string
	Description      string
	Tools            mo.Option[[]string]
	Instructions     mo.Option[string]
	InstructionsFile mo.Option[string]
}

// HasCustomization reports whether the orchestrator config defines tools or instructions.
func (a OrchestratorAgent) HasCustomization() bool {
	if a.Tools.IsPresent() || a.InstructionsFile.IsPresent() {
		return true
	}
	if inline, ok := a.Instructions.Get(); ok && strings.TrimSpace(inline) != "" {
		return true
	}
	return false
}

// ResolvedBody combines non-empty trimmed inline and file instructions separated by a blank line.
func (a OrchestratorAgent) ResolvedBody() (string, error) {
	inline := ""
	if v, ok := a.Instructions.Get(); ok {
		inline = strings.TrimSpace(v)
	}
	fileBody := ""
	if path, ok := a.InstructionsFile.Get(); ok {
		data, err := os.ReadFile(path) //nolint:gosec // The operator owns the validated instructions_file path.
		if err != nil {
			return "", fmt.Errorf("read instructions_file %q: %w", path, err)
		}
		fileBody = strings.TrimSpace(string(data))
	}
	if inline == "" {
		return fileBody, nil
	}
	if fileBody == "" {
		return inline, nil
	}
	return inline + orchestratorInstructionsSeparator + fileBody, nil
}

// LoadOrchestratorAgent reads and validates the orchestrator section from the selected Subfleet configuration.
func LoadOrchestratorAgent(path string) (mo.Option[OrchestratorAgent], error) {
	if path == "" {
		return loadOrchestratorAgent(env.DefaultPath, false, true)
	}
	return loadOrchestratorAgent(path, true, true)
}

// LoadOrchestratorAgentForUninstall reads orchestrator config without requiring instructions_file to exist.
func LoadOrchestratorAgentForUninstall(path string) (mo.Option[OrchestratorAgent], error) {
	if path == "" {
		return loadOrchestratorAgent(env.DefaultPath, false, false)
	}
	return loadOrchestratorAgent(path, true, false)
}

// loadOrchestratorAgent treats a missing implicit config file or empty YAML as absent.
func loadOrchestratorAgent(path string, explicit, verifyInstructionsFile bool) (mo.Option[OrchestratorAgent], error) {
	resolvedPath, err := env.ResolvePath(path, "")
	if err != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("resolve configuration path: %w", err)
	}
	var doc struct {
		Orchestrator yaml.Node `yaml:"orchestrator"`
	}
	if readErr := fields.ReadFile(resolvedPath, &doc); readErr != nil {
		if (!explicit && errors.Is(readErr, fs.ErrNotExist)) || errors.Is(readErr, io.EOF) {
			return mo.None[OrchestratorAgent](), nil
		}
		return mo.None[OrchestratorAgent](), readErr
	}
	node := dereference(&doc.Orchestrator)
	if node.Kind == 0 {
		return mo.None[OrchestratorAgent](), nil
	}
	if node.Kind != yaml.MappingNode {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: expected a mapping, got %s", node.ShortTag())
	}
	var nodes map[string]yaml.Node
	if decodeErr := node.Decode(&nodes); decodeErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", decodeErr)
	}
	top := fields.New(filepath.Dir(resolvedPath), nodes)
	if _, permErr := readPermissions(top, true); permErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", permErr)
	}
	agent, parseErr := readOrchestratorAgent(top, verifyInstructionsFile)
	if parseErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", parseErr)
	}
	if emptyErr := top.CheckEmpty(); emptyErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", emptyErr)
	}
	return mo.Some(agent), nil
}

// readOrchestratorAgent decodes and validates orchestrator agent fields from an orchestrator mapping.
func readOrchestratorAgent(f fields.Fields, verifyInstructionsFile bool) (OrchestratorAgent, error) {
	agentName := defaultOrchestratorAgentName
	description := defaultOrchestratorAgentDescription
	var (
		tools            []string
		instructions     string
		instructionsFile string
	)
	toolsSet := f.Has(orchestratorToolsKey)
	if err := errors.Join(
		f.ReadNonempty(orchestratorAgentNameKey, &agentName),
		f.ReadNonempty(orchestratorDescriptionKey, &description),
		f.Read(orchestratorToolsKey, &tools),
		f.Read(orchestratorInstructionsKey, &instructions),
		f.ReadPath(orchestratorInstructionsFileKey, &instructionsFile),
	); err != nil {
		return OrchestratorAgent{}, err
	}
	if !validOrchestratorAgentName(agentName) {
		return OrchestratorAgent{}, fmt.Errorf(
			"%s %q must be a safe filename without whitespace or path separators",
			orchestratorAgentNameKey,
			agentName,
		)
	}
	if verifyInstructionsFile && instructionsFile != "" {
		if err := checkInstructions(instructionsFile); err != nil {
			return OrchestratorAgent{}, err
		}
	}
	toolsOpt := mo.None[[]string]()
	if toolsSet {
		if tools == nil {
			tools = []string{}
		}
		toolsOpt = mo.Some(tools)
	}
	instructionsOpt := mo.None[string]()
	if strings.TrimSpace(instructions) != "" {
		instructionsOpt = mo.Some(instructions)
	}
	instructionsFileOpt := mo.None[string]()
	if instructionsFile != "" {
		instructionsFileOpt = mo.Some(instructionsFile)
	}
	return OrchestratorAgent{
		AgentName:        agentName,
		Description:      description,
		Tools:            toolsOpt,
		Instructions:     instructionsOpt,
		InstructionsFile: instructionsFileOpt,
	}, nil
}

// validOrchestratorAgentName checks that name is safe as a single <name>.md filename.
func validOrchestratorAgentName(name string) bool {
	if !validName(name) || !utf8.ValidString(name) {
		return false
	}
	if name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.ContainsFunc(name, unicode.IsSpace) {
		return false
	}
	return filepath.Base(name) == name
}
