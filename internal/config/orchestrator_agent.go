package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
)

// YAML keys, separator, and tag constants used when decoding the orchestrator section.
const (
	orchestratorAgentNameKey          = "agent_name"
	orchestratorManagedKey            = "managed"
	orchestratorClientsKey            = "clients"
	orchestratorInstructionsKey       = "instructions"
	orchestratorInstructionsFileKey   = "instructions_file"
	orchestratorInstructionsSeparator = "\n\n"
	nullTag                           = "!!null"
)

// OrchestratorAgent holds the optional orchestrator agent definition settings from config.yaml.
type OrchestratorAgent struct {
	// AgentName is the filename stem used when installing the orchestrator definition.
	AgentName string
	// Clients maps registered orchestrator client names to their encoded settings payloads.
	Clients map[string][]byte
	// instructions holds optional inline orchestrator instructions when non-blank.
	instructions mo.Option[string]
	// instructionsFile holds the resolved path to an optional instructions file.
	instructionsFile mo.Option[string]
}

// HasInstructions reports whether the orchestrator config defines inline or file instructions.
func (a OrchestratorAgent) HasInstructions() bool {
	if a.instructionsFile.IsPresent() {
		return true
	}
	if inline, ok := a.instructions.Get(); ok && strings.TrimSpace(inline) != "" {
		return true
	}
	return false
}

// ResolvedBody combines non-empty trimmed inline and file instructions separated by a blank line.
func (a OrchestratorAgent) ResolvedBody() (string, error) {
	return resolveInstructions(a.instructions.OrEmpty(), a.instructionsFile)
}

// resolveInstructions reads file when present and joins trimmed inline and file bodies.
func resolveInstructions(inline string, file mo.Option[string]) (string, error) {
	fileBody := ""
	if path, ok := file.Get(); ok {
		data, err := os.ReadFile(path) //nolint:gosec // The operator owns the validated instructions_file path.
		if err != nil {
			return "", fmt.Errorf("read instructions_file %q: %w", path, err)
		}
		fileBody = strings.TrimSpace(string(data))
	}
	return joinInstructions(strings.TrimSpace(inline), fileBody), nil
}

// joinInstructions concatenates two non-empty instruction blocks with a blank line separator.
func joinInstructions(first, second string) string {
	if first == "" {
		return second
	}
	if second == "" {
		return first
	}
	return first + orchestratorInstructionsSeparator + second
}

// LoadOrchestratorAgent reads and validates the orchestrator section from the selected Subfleet configuration.
func LoadOrchestratorAgent(
	path string,
	clients map[string]OrchestratorClientConfigDecoder,
) (mo.Option[OrchestratorAgent], error) {
	if path == "" {
		return loadOrchestratorAgent(env.DefaultPath, clients, false, true)
	}
	return loadOrchestratorAgent(path, clients, true, true)
}

// LoadOrchestratorAgentForUninstall reads orchestrator config for uninstall without requiring
// instructions_file to exist or validating orchestrator.clients settings.
func LoadOrchestratorAgentForUninstall(path string) (mo.Option[OrchestratorAgent], error) {
	if path == "" {
		return loadOrchestratorAgent(env.DefaultPath, nil, false, false)
	}
	return loadOrchestratorAgent(path, nil, true, false)
}

// loadOrchestratorAgent treats a missing implicit config file or empty YAML as absent.
func loadOrchestratorAgent(
	path string,
	clients map[string]OrchestratorClientConfigDecoder,
	explicit, validateDetails bool,
) (mo.Option[OrchestratorAgent], error) {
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
	// Managed choices belong only to daemon launches, never to client setup.
	_, _ = top.TakeNode(orchestratorManagedKey)
	agent, parseErr := readOrchestratorAgent(top, clients, validateDetails)
	if parseErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", parseErr)
	}
	if emptyErr := top.CheckEmpty(); emptyErr != nil {
		return mo.None[OrchestratorAgent](), fmt.Errorf("orchestrator: %w", emptyErr)
	}
	return mo.Some(agent), nil
}

// readOrchestratorAgent decodes and validates orchestrator agent fields from an orchestrator mapping.
func readOrchestratorAgent(
	f fields.Fields,
	clientDecoders map[string]OrchestratorClientConfigDecoder,
	validateDetails bool,
) (OrchestratorAgent, error) {
	agentName := domainconfig.DefaultOrchestratorAgentName
	var (
		instructions     string
		instructionsFile string
	)
	if err := errors.Join(
		f.ReadNonempty(orchestratorAgentNameKey, &agentName),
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
	if validateDetails && instructionsFile != "" {
		if err := checkInstructions(instructionsFile); err != nil {
			return OrchestratorAgent{}, err
		}
	}
	var clients map[string][]byte
	if validateDetails {
		var err error
		clients, err = readOrchestratorClients(f, clientDecoders)
		if err != nil {
			return OrchestratorAgent{}, err
		}
	} else {
		_, _ = f.TakeNode(orchestratorClientsKey)
		clients = map[string][]byte{}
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
		Clients:          clients,
		instructions:     instructionsOpt,
		instructionsFile: instructionsFileOpt,
	}, nil
}

// readOrchestratorClients decodes optional client-specific settings under orchestrator.clients.
func readOrchestratorClients(
	f fields.Fields,
	clientDecoders map[string]OrchestratorClientConfigDecoder,
) (map[string][]byte, error) {
	clientsNode, ok := f.TakeNode(orchestratorClientsKey)
	if !ok {
		return map[string][]byte{}, nil
	}
	if clientsNode.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a mapping, got %s", orchestratorClientsKey, clientsNode.ShortTag())
	}
	var clientNodes map[string]yaml.Node
	if err := clientsNode.Decode(&clientNodes); err != nil {
		return nil, fmt.Errorf("%s: %w", orchestratorClientsKey, err)
	}
	if len(clientNodes) == 0 {
		return map[string][]byte{}, nil
	}
	decoded := make(map[string][]byte, len(clientNodes))
	for _, clientName := range slices.Sorted(maps.Keys(clientNodes)) {
		decoder, known := clientDecoders[clientName]
		if !known {
			return nil, fmt.Errorf(
				"%s.%s: unknown orchestrator client %q",
				orchestratorClientsKey,
				clientName,
				clientName,
			)
		}
		rawNode := clientNodes[clientName]
		node := dereference(&rawNode)
		var clientMap map[string]yaml.Node
		switch {
		case node.Kind == 0 || (node.Kind == yaml.ScalarNode && node.ShortTag() == nullTag):
			clientMap = nil
		case node.Kind != yaml.MappingNode:
			return nil, fmt.Errorf(
				"%s.%s: expected a mapping, got %s",
				orchestratorClientsKey,
				clientName,
				node.ShortTag(),
			)
		default:
			if err := node.Decode(&clientMap); err != nil {
				return nil, fmt.Errorf("%s.%s: %w", orchestratorClientsKey, clientName, err)
			}
		}
		encoded, err := decoder.DecodeClient(fields.New(f.Base(), clientMap))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", orchestratorClientsKey, clientName, err)
		}
		decoded[clientName] = encoded
	}
	return decoded, nil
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
