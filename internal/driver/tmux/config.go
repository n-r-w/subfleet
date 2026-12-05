package tmux

import (
	"encoding/json/v2"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/n-r-w/subfleet-go/internal/config"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

// ConfigDecoder validates terminal and Antigravity configuration.
type ConfigDecoder struct {
	checkArgs func(args []string, agentSelected bool) error
}

// ConfigDecoder supplies both daemon-wide and installation-specific configuration.
var (
	_ config.DriverConfigDecoder = (*ConfigDecoder)(nil)
	_ config.ServerConfigDecoder = (*ConfigDecoder)(nil)
)

// NewConfigDecoder constructs the stateless tmux configuration decoder.
func NewConfigDecoder(checkArgs func(args []string, agentSelected bool) error) *ConfigDecoder {
	return &ConfigDecoder{checkArgs: checkArgs}
}

// defaultSocket names the daemon's dedicated tmux server.
const defaultSocket = "subfleet"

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
	const socketKey = "tmux_socket"
	options := serverSettings{Socket: defaultSocket}
	if err := fields.Read(socketKey, &options.Socket); err != nil {
		return nil, err
	}
	if err := options.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(options)
}

// decodeServer reads the validated daemon settings without substituting a socket on failure.
func decodeServer(data []byte) (serverSettings, error) {
	var options serverSettings
	if err := json.Unmarshal(data, &options); err != nil {
		return serverSettings{}, err
	}
	return options, options.validate()
}

// validate rejects invalid socket names before any terminal operation.
func (s serverSettings) validate() error {
	if strings.TrimSpace(s.Socket) == "" || strings.ContainsAny(s.Socket, "/\x00") {
		return errors.New("tmux_socket must be a nonempty socket name without a path separator")
	}
	return nil
}

// DecodeBackend validates one Antigravity installation and its terminal settings.
func (d *ConfigDecoder) DecodeBackend(fields config.Fields, backend policy.Backend) (policy.Backend, error) {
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
		Columns:               columns,
		Rows:                  rows,
		AcknowledgmentTimeout: acknowledgmentTimeout,
		PromptJitter:          jitter,
		DataDir:               defaultDataDir,
		AgentsDir:             defaultAgentsDir,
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
	if err := options.validate(); err != nil {
		return policy.Backend{}, err
	}
	if err := d.checkArgs(backend.ExtraArgs, false); err != nil {
		return policy.Backend{}, err
	}
	data, err := json.Marshal(options)
	backend.Settings = data
	return backend, err
}

// validate checks authored and saved terminal settings before they can reach a process.
func (options backendSettings) validate() error {
	if options.Columns <= 0 || options.Rows <= 0 {
		return errors.New("tmux_cols and tmux_rows must be positive")
	}
	if seconds(options.AcknowledgmentTimeout) <= 0 || !validDuration(options.AcknowledgmentTimeout) {
		return errors.New("acknowledgment_timeout_seconds must be finite and positive")
	}
	if options.PromptJitter < 0 || !validDuration(options.PromptJitter) {
		return errors.New("prompt_jitter_seconds must be finite and nonnegative")
	}
	if options.DataDir == "" || options.AgentsDir == "" {
		return errors.New("data_dir and agents_dir must not be empty")
	}
	return nil
}

// validDuration reports whether the configured seconds fit the daemon's monotonic clock.
func validDuration(value float64) bool {
	const maxDuration = float64(math.MaxInt64) / float64(time.Second)
	return value >= 0 && value < maxDuration
}

// DecodeAgent validates Antigravity's role options and mutually exclusive input sources.
func (d *ConfigDecoder) DecodeAgent(fields config.Fields, agent policy.Agent, backend policy.Backend) ([]byte, error) {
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
	generated := definesAgent(agent)
	if options.UseAgent != "" && generated {
		return nil, errors.New(
			"use_agent cannot be combined with instructions, instructions_file, tools or exclude_tools",
		)
	}
	if err := d.checkArgs(backend.ExtraArgs, generated || options.UseAgent != ""); err != nil {
		return nil, err
	}
	return json.Marshal(options)
}
