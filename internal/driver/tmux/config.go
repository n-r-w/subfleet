package tmux

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/n-r-w/subfleet-go/internal/config"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
)

// ConfigDecoder validates terminal and registered profile configuration.
type ConfigDecoder struct {
	profiles map[driver.ProfileKind]ProfileRegistration
}

// ConfigDecoder supplies both daemon-wide and installation-specific configuration.
var (
	_ config.DriverConfigDecoder = (*ConfigDecoder)(nil)
	_ config.ServerConfigDecoder = (*ConfigDecoder)(nil)
)

// NewConfigDecoder constructs the stateless tmux configuration decoder.
func NewConfigDecoder(profiles map[driver.ProfileKind]ProfileRegistration) *ConfigDecoder {
	return &ConfigDecoder{profiles: profiles}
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

// agentSettings stores terminal profile role-specific CLI selections.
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

// DecodeBackend validates one terminal installation and its profile settings.
func (d *ConfigDecoder) DecodeBackend(fields config.Fields, backend policy.Backend) (policy.Backend, error) {
	const (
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
	reg, profile, err := d.defaultProfile(backend.Profile)
	if err != nil {
		return policy.Backend{}, err
	}
	if backend.Bin == "" {
		backend.Bin = reg.DefaultBin
	}
	options := backendSettings{
		Columns:               columns,
		Rows:                  rows,
		AcknowledgmentTimeout: acknowledgmentTimeout,
		PromptJitter:          jitter,
		DataDir:               reg.DefaultDataDir,
		AgentsDir:             reg.DefaultAgentsDir,
	}
	if readErr := errors.Join(
		fields.Read(columnsKey, &options.Columns),
		fields.Read(rowsKey, &options.Rows),
		fields.Read(ackTimeoutKey, &options.AcknowledgmentTimeout),
		fields.Read(jitterKey, &options.PromptJitter),
		fields.ReadPath(dataDirKey, &options.DataDir),
		fields.ReadPath(agentsDirKey, &options.AgentsDir),
		fields.CheckEmpty(),
	); readErr != nil {
		return policy.Backend{}, readErr
	}
	if valErr := options.validate(); valErr != nil {
		return policy.Backend{}, valErr
	}
	if argsErr := profile.ValidateExtraArgs(backend.ExtraArgs, false); argsErr != nil {
		return policy.Backend{}, argsErr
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

// DecodeAgent validates profile role options and mutually exclusive input sources.
func (d *ConfigDecoder) DecodeAgent(fields config.Fields, agent policy.Agent, backend policy.Backend) ([]byte, error) {
	const (
		useAgentKey = "use_agent"
		modeKey     = "mode"
	)
	_, profile, err := d.defaultProfile(backend.Profile)
	if err != nil {
		return nil, err
	}
	var options agentSettings
	if readErr := errors.Join(
		fields.Read(useAgentKey, &options.UseAgent),
		fields.Read(modeKey, &options.Mode),
		fields.CheckEmpty(),
	); readErr != nil {
		return nil, readErr
	}
	generated := definesAgent(agent)
	if options.UseAgent != "" && generated {
		return nil, errors.New(
			"use_agent cannot be combined with instructions, instructions_file, tools or exclude_tools",
		)
	}
	if argsErr := profile.ValidateExtraArgs(backend.ExtraArgs, generated || options.UseAgent != ""); argsErr != nil {
		return nil, argsErr
	}
	return json.Marshal(options)
}

// defaultProfile resolves the registered profile and its newest compatibility route for config validation.
func (d *ConfigDecoder) defaultProfile(kind driver.ProfileKind) (ProfileRegistration, Profile, error) {
	reg, ok := d.profiles[kind]
	if !ok {
		return ProfileRegistration{}, nil, fmt.Errorf("unknown terminal profile %q", kind)
	}
	profile, ok := reg.Compatibility.Default()
	if !ok {
		return ProfileRegistration{}, nil, fmt.Errorf("terminal profile %q has no compatibility routes", kind)
	}
	return reg, profile, nil
}
