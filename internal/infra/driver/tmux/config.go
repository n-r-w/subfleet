package tmux

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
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
	Socket string `json:"tmux_socket"` // Socket names the dedicated tmux server socket.
}

// backendSettings stores shared tmux options alongside opaque profile backend settings.
type backendSettings struct {
	Columns int `json:"tmux_cols"` // Columns sets the initial pane width.
	Rows    int `json:"tmux_rows"` // Rows sets the initial pane height.
	// AcknowledgmentTimeout bounds how long input dispatch waits for native ack.
	AcknowledgmentTimeout float64 `json:"acknowledgment_timeout_seconds"`
	// PromptJitter caps the random delay before the first prompt.
	PromptJitter    float64 `json:"prompt_jitter_seconds"`
	ProfileSettings []byte  `json:"profile_settings,omitempty"` // ProfileSettings holds opaque profile JSON.
}

// DecodeServer validates the tmux socket name without accessing any socket.
func (*ConfigDecoder) DecodeServer(fields configfields.Fields) ([]byte, error) {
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

// AuthoredType identifies this decoder in the YAML backend catalog.
func (*ConfigDecoder) AuthoredType() string {
	const authoredType = "tmux"
	return authoredType
}

// DecodeBackend validates shared tmux backend fields and delegates remaining keys to the profile.
func (d *ConfigDecoder) DecodeBackend(
	fields configfields.Fields, backend policy.Backend, authoredProfile mo.Option[driver.ProfileKind],
) (policy.Backend, error) {
	if authoredProfile.IsNone() {
		return policy.Backend{}, fmt.Errorf("backend type %q requires profile", d.AuthoredType())
	}
	backend.Profile = authoredProfile.OrEmpty()
	const (
		columns               = 200
		rows                  = 50
		acknowledgmentTimeout = 15
		jitter                = 5
		columnsKey            = "tmux_cols"
		rowsKey               = "tmux_rows"
		ackTimeoutKey         = "acknowledgment_timeout_seconds"
		jitterKey             = "prompt_jitter_seconds"
	)
	profile, err := d.defaultProfile(backend.Profile)
	if err != nil {
		return policy.Backend{}, err
	}
	options := backendSettings{
		Columns:               columns,
		Rows:                  rows,
		AcknowledgmentTimeout: acknowledgmentTimeout,
		PromptJitter:          jitter,
		ProfileSettings:       nil,
	}
	if readErr := errors.Join(
		fields.Read(columnsKey, &options.Columns),
		fields.Read(rowsKey, &options.Rows),
		fields.Read(ackTimeoutKey, &options.AcknowledgmentTimeout),
		fields.Read(jitterKey, &options.PromptJitter),
	); readErr != nil {
		return policy.Backend{}, readErr
	}
	if valErr := options.validate(); valErr != nil {
		return policy.Backend{}, valErr
	}
	decoded, err := profile.DecodeBackend(fields, backend)
	if err != nil {
		return policy.Backend{}, err
	}
	backend.Bin = decoded.Bin
	options.ProfileSettings = decoded.Settings
	data, err := json.Marshal(options)
	backend.Settings = data
	return backend, err
}

// validate checks authored and saved tmux settings before they can reach a process.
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
	return nil
}

// validDuration reports whether the configured seconds fit the daemon's monotonic clock.
func validDuration(value float64) bool {
	const maxDuration = float64(math.MaxInt64) / float64(time.Second)
	return value >= 0 && value < maxDuration
}

// DecodeAgent delegates terminal role option decoding and validation to the registered profile.
func (d *ConfigDecoder) DecodeAgent(
	fields configfields.Fields,
	agent policy.Agent,
	backend policy.Backend,
) ([]byte, error) {
	profile, err := d.defaultProfile(backend.Profile)
	if err != nil {
		return nil, err
	}
	return profile.DecodeAgent(fields, agent, backend)
}

// defaultProfile resolves the registered profile's newest compatibility route for config validation.
func (d *ConfigDecoder) defaultProfile(kind driver.ProfileKind) (Profile, error) {
	reg, ok := d.profiles[kind]
	if !ok {
		return nil, fmt.Errorf("unknown terminal profile %q", kind)
	}
	profile, ok := reg.Compatibility.Default()
	if !ok {
		return nil, fmt.Errorf("terminal profile %q has no compatibility routes", kind)
	}
	return profile, nil
}
