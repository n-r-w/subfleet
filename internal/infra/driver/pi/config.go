package pi

import (
	"encoding/json/v2"
	"errors"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
)

// sessionDirKey names the native session directory option for installations and roles.
const sessionDirKey = "session_dir"

// ConfigDecoder validates Pi installation and role settings.
type ConfigDecoder struct {
	validateExtraArgs func(args []string) error
}

// ConfigDecoder supplies Pi installation and role settings to the loader.
var _ config.DriverConfigDecoder = (*ConfigDecoder)(nil)

// NewConfigDecoder constructs the stateless Pi configuration decoder.
func NewConfigDecoder() *ConfigDecoder {
	return newConfigDecoderWithCompatibility(defaultCompatibility())
}

// newConfigDecoderWithCompatibility constructs a Pi configuration decoder using the given compatibility table.
func newConfigDecoderWithCompatibility(compatibility compat.Compatibility[operations]) *ConfigDecoder {
	ops, ok := compatibility.Default()
	if !ok {
		return &ConfigDecoder{validateExtraArgs: nil}
	}
	return &ConfigDecoder{validateExtraArgs: ops.validateExtraArgs}
}

// backendSettings stores installation-specific Pi options.
type backendSettings struct {
	SessionDir string `json:"session_dir"`
}

// agentSettings stores role-specific Pi options.
type agentSettings struct {
	SessionDir          string `json:"session_dir"`
	UseAgent            string `json:"use_agent"`
	ReplaceSystemPrompt bool   `json:"replace_system_prompt"`
}

// DecodeBackend validates a Pi installation and resolves its native session path.
func (d *ConfigDecoder) DecodeBackend(f fields.Fields, backend policy.Backend) (policy.Backend, error) {
	const defaultBin = "pi"
	if backend.Bin == "" {
		backend.Bin = defaultBin
	}
	var options backendSettings
	if err := errors.Join(f.ReadPath(sessionDirKey, &options.SessionDir), f.CheckEmpty()); err != nil {
		return policy.Backend{}, err
	}
	if d.validateExtraArgs == nil {
		return policy.Backend{}, errors.New("no Pi compatibility route is configured")
	}
	if err := d.validateExtraArgs(backend.ExtraArgs); err != nil {
		return policy.Backend{}, err
	}
	data, err := json.Marshal(options)
	backend.Settings = data
	return backend, err
}

// DecodeAgent validates the Pi options for a role.
func (*ConfigDecoder) DecodeAgent(f fields.Fields, _ policy.Agent, _ policy.Backend) ([]byte, error) {
	const (
		useAgentKey            = "use_agent"
		replaceSystemPromptKey = "replace_system_prompt"
	)
	var options agentSettings
	if err := errors.Join(
		f.ReadPath(sessionDirKey, &options.SessionDir),
		f.Read(useAgentKey, &options.UseAgent),
		f.Read(replaceSystemPromptKey, &options.ReplaceSystemPrompt),
		f.CheckEmpty(),
	); err != nil {
		return nil, err
	}
	return json.Marshal(options)
}
