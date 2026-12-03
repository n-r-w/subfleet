package tmux

import (
	"encoding/json/v2"
	"errors"
	"math"
	"strings"

	"github.com/n-r-w/subfleet-go/internal/config"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

// ConfigDecoder validates terminal and Antigravity configuration.
type ConfigDecoder struct{}

// ConfigDecoder supplies both daemon-wide and installation-specific configuration.
var (
	_ config.DriverConfigDecoder = (*ConfigDecoder)(nil)
	_ config.ServerConfigDecoder = (*ConfigDecoder)(nil)
)

// NewConfigDecoder constructs the stateless tmux configuration decoder.
func NewConfigDecoder() *ConfigDecoder { return &ConfigDecoder{} }

// serverSettings stores the daemon-wide named tmux socket.
type serverSettings struct {
	Socket string `json:"tmux_socket"`
}

// backendSettings stores driver and profile options for one terminal installation.
type backendSettings struct {
	Columns               int     `json:"tmux_cols"`
	Rows                  int     `json:"tmux_rows"`
	AcknowledgmentTimeout float64 `json:"acknowledgment_timeout_seconds"`
	PromptJitter          float64 `json:"prompt_jitter_seconds"`
	DataDir               string  `json:"data_dir"`
	AgentsDir             string  `json:"agents_dir"`
}

// agentSettings stores Antigravity role-specific CLI selections.
type agentSettings struct {
	UseAgent string `json:"use_agent"`
	Mode     string `json:"mode"`
}

// DecodeServer validates the tmux socket name without accessing any socket.
func (*ConfigDecoder) DecodeServer(fields config.Fields) ([]byte, error) {
	const (
		defaultSocket = "subfleet"
		socketKey     = "tmux_socket"
	)
	options := serverSettings{Socket: defaultSocket}
	if err := fields.Read(socketKey, &options.Socket); err != nil {
		return nil, err
	}
	if strings.TrimSpace(options.Socket) == "" || strings.ContainsRune(options.Socket, '/') {
		return nil, errors.New("tmux_socket must be a nonempty socket name without a path separator")
	}
	return json.Marshal(options)
}

// DecodeBackend validates one Antigravity installation and its terminal settings.
func (*ConfigDecoder) DecodeBackend(fields config.Fields, backend policy.Backend) (policy.Backend, error) {
	const (
		defaultBin            = "agy"
		defaultDataDir        = "~/.gemini/antigravity-cli"
		defaultAgentsDir      = "~/.gemini/config/agents"
		columns               = 200
		rows                  = 50
		acknowledgmentTimeout = 15
		jitter                = 5
		columnsKey            = "tmux_cols"
		rowsKey               = "tmux_rows"
		ackTimeoutKey         = "acknowledgment_timeout_seconds"
		jitterKey             = "prompt_jitter_seconds"
		dataDirKey            = "data_dir"
		agentsDirKey          = "agents_dir"
	)
	if backend.Bin == "" {
		backend.Bin = defaultBin
	}
	options := backendSettings{
		Columns: columns, Rows: rows, AcknowledgmentTimeout: acknowledgmentTimeout,
		PromptJitter: jitter, DataDir: defaultDataDir, AgentsDir: defaultAgentsDir,
	}
	if err := errors.Join(
		fields.Read(columnsKey, &options.Columns),
		fields.Read(rowsKey, &options.Rows),
		fields.Read(ackTimeoutKey, &options.AcknowledgmentTimeout),
		fields.Read(jitterKey, &options.PromptJitter),
		fields.ReadPath(dataDirKey, &options.DataDir),
		fields.ReadPath(agentsDirKey, &options.AgentsDir),
		fields.CheckEmpty(),
	); err != nil {
		return policy.Backend{}, err
	}
	if options.Columns <= 0 || options.Rows <= 0 {
		return policy.Backend{}, errors.New("tmux_cols and tmux_rows must be positive")
	}
	if options.AcknowledgmentTimeout <= 0 || !finite(options.AcknowledgmentTimeout) {
		return policy.Backend{}, errors.New("acknowledgment_timeout_seconds must be finite and positive")
	}
	if options.PromptJitter < 0 || !finite(options.PromptJitter) {
		return policy.Backend{}, errors.New("prompt_jitter_seconds must be finite and nonnegative")
	}
	if options.DataDir == "" || options.AgentsDir == "" {
		return policy.Backend{}, errors.New("data_dir and agents_dir must not be empty")
	}
	data, err := json.Marshal(options)
	backend.Settings = data
	return backend, err
}

// finite reports whether a configuration duration is neither infinite nor NaN.
func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

// DecodeAgent validates Antigravity's role options and mutually exclusive input sources.
func (*ConfigDecoder) DecodeAgent(fields config.Fields, agent policy.Agent) ([]byte, error) {
	const (
		useAgentKey = "use_agent"
		modeKey     = "mode"
	)
	var options agentSettings
	if err := errors.Join(
		fields.Read(useAgentKey, &options.UseAgent),
		fields.Read(modeKey, &options.Mode),
		fields.CheckEmpty(),
	); err != nil {
		return nil, err
	}
	if options.UseAgent != "" &&
		(agent.Instructions != "" || agent.InstructionsFile != "" || agent.Tools != nil || agent.ExcludeTools != nil) {
		return nil, errors.New(
			"use_agent cannot be combined with instructions, instructions_file, tools or exclude_tools",
		)
	}
	return json.Marshal(options)
}
