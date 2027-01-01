package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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
	// instructions holds the loaded body, including explicitly configured empty files.
	instructions mo.Option[string]
}

// HasInstructions distinguishes an empty instruction file from an absent definition.
func (a OrchestratorAgent) HasInstructions() bool {
	return a.instructions.IsSome()
}

// ResolvedBody returns the instructions captured at configuration load.
func (a OrchestratorAgent) ResolvedBody() string {
	return a.instructions.OrEmpty()
}

// readInstructionsFile expands fragments relative to the authored file, preserving whitespace.
func readInstructionsFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := fields.ReadRegularFile(path)
	if err != nil {
		return "", fmt.Errorf("instructions_file %q: %w", path, err)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("instructions_file %q is not UTF-8", path)
	}
	body, err := expandReferences(string(data), filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("instructions_file %q: %w", path, err)
	}
	return body, nil
}

// orchestratorBody trims each authored block before combining shared or managed instructions.
func orchestratorBody(inline, fileBody string) string {
	return joinInstructions(strings.TrimSpace(inline), strings.TrimSpace(fileBody))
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

// SetupConfig contains only the settings used to install or remove client entries.
type SetupConfig struct {
	// Agent is absent when the file has no orchestrator section.
	Agent mo.Option[OrchestratorAgent]
	// URL overrides the bridge and hook default endpoint.
	URL string
	// StateDir overrides the hook state directory.
	StateDir string
}

// LoadSetup skips installation-only settings when removing an existing registration.
func LoadSetup(path string, clients map[string]OrchestratorClientConfigDecoder, uninstall bool) (SetupConfig, error) {
	if path == "" {
		return loadSetup(env.DefaultPath, clients, false, uninstall)
	}
	return loadSetup(path, clients, true, uninstall)
}

// loadSetup permits missing implicit files and empty documents.
func loadSetup(
	path string,
	clients map[string]OrchestratorClientConfigDecoder,
	explicit, uninstall bool,
) (SetupConfig, error) {
	resolvedPath, err := env.ResolvePath(path, "")
	if err != nil {
		return SetupConfig{}, fmt.Errorf("resolve configuration path: %w", err)
	}
	var doc struct {
		Server       yaml.Node `yaml:"server"`
		Orchestrator yaml.Node `yaml:"orchestrator"`
	}
	if readErr := fields.ReadFile(resolvedPath, &doc); readErr != nil {
		if (!explicit && errors.Is(readErr, fs.ErrNotExist)) || errors.Is(readErr, io.EOF) {
			return SetupConfig{}, nil
		}
		return SetupConfig{}, readErr
	}
	base := filepath.Dir(resolvedPath)
	var cfg SetupConfig
	if !uninstall && !doc.Server.IsZero() {
		if serverErr := cfg.readServer(base, doc.Server); serverErr != nil {
			return SetupConfig{}, serverErr
		}
	}
	cfg.Agent, err = decodeSetupAgent(base, dereference(&doc.Orchestrator), clients, !uninstall)
	return cfg, err
}

// readServer selects only values that can be persisted in static client commands.
func (c *SetupConfig) readServer(base string, node yaml.Node) error {
	srv := defaultDocument().Server.Connection
	if err := node.Decode(&srv); err != nil {
		return fmt.Errorf("server: %w", err)
	}
	port, err := srv.listenPort()
	if err != nil {
		return err
	}
	if port == 0 {
		return errors.New("server.port must be nonzero for setup; a dynamic port cannot be saved in client commands")
	}
	if port != env.DefaultPort {
		c.URL = env.DaemonURL(port)
	}
	if srv.StateDir == env.DefaultStateDirPath {
		return nil
	}
	state, err := srv.resolveStateDir(base)
	if err != nil {
		return err
	}
	defaultDir, err := env.DefaultStateDir()
	if err != nil {
		return err
	}
	if state != defaultDir {
		c.StateDir = state
	}
	return nil
}

// decodeSetupAgent preserves the distinction between absent and empty orchestrator settings.
func decodeSetupAgent(
	base string,
	node *yaml.Node,
	clients map[string]OrchestratorClientConfigDecoder,
	validateDetails bool,
) (mo.Option[OrchestratorAgent], error) {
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
	top := fields.New(base, nodes)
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
	var clients map[string][]byte
	var body string
	if validateDetails {
		fileBody, err := readInstructionsFile(instructionsFile)
		if err != nil {
			return OrchestratorAgent{}, err
		}
		body = orchestratorBody(instructions, fileBody)
		clients, err = readOrchestratorClients(f, clientDecoders)
		if err != nil {
			return OrchestratorAgent{}, err
		}
	} else {
		_, _ = f.TakeNode(orchestratorClientsKey)
		clients = map[string][]byte{}
	}
	return OrchestratorAgent{
		AgentName:    agentName,
		Clients:      clients,
		instructions: mo.TupleToOption(body, strings.TrimSpace(instructions) != "" || instructionsFile != ""),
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
