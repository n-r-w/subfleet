package codex

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/config"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/driver/codex/launch"
	"github.com/n-r-w/subfleet-go/internal/driver/common"
)

// ConfigDecoder validates Codex installation and role settings.
type ConfigDecoder struct {
	validateExtraArgs func(args []string) error
}

// ConfigDecoder supplies Codex installation and role settings to the loader.
var _ config.DriverConfigDecoder = (*ConfigDecoder)(nil)

// NewConfigDecoder constructs the stateless Codex configuration decoder.
func NewConfigDecoder() *ConfigDecoder {
	return newConfigDecoderWithCompatibility(defaultCompatibility())
}

// newConfigDecoderWithCompatibility constructs a Codex configuration decoder using the given compatibility table.
func newConfigDecoderWithCompatibility(compatibility common.Compatibility[operations]) *ConfigDecoder {
	ops, ok := compatibility.Default()
	if !ok {
		return &ConfigDecoder{validateExtraArgs: nil}
	}
	return &ConfigDecoder{validateExtraArgs: ops.validateExtraArgs}
}

// DecodeBackend validates a Codex installation and resolves its native directory.
func (d *ConfigDecoder) DecodeBackend(fields config.Fields, backend policy.Backend) (policy.Backend, error) {
	const (
		defaultBin = "codex"
		homeKey    = "codex_home"
	)
	if backend.Bin == "" {
		backend.Bin = defaultBin
	}
	var options launch.BackendSettings
	if err := errors.Join(fields.ReadPath(homeKey, &options.Home), fields.CheckEmpty()); err != nil {
		return policy.Backend{}, err
	}
	if d.validateExtraArgs == nil {
		return policy.Backend{}, errors.New("no Codex compatibility route is configured")
	}
	if err := d.validateExtraArgs(backend.ExtraArgs); err != nil {
		return policy.Backend{}, err
	}
	data, err := json.Marshal(options)
	backend.Settings = data
	return backend, err
}

// DecodeAgent validates the Codex sandbox and rejects unsupported tool filters.
func (*ConfigDecoder) DecodeAgent(fields config.Fields, agent policy.Agent, _ policy.Backend) ([]byte, error) {
	const modeKey = "mode"
	options := launch.AgentSettings{Mode: launch.WorkspaceWrite}
	if err := errors.Join(fields.Read(modeKey, &options.Mode), fields.CheckEmpty()); err != nil {
		return nil, err
	}
	if agent.Tools != nil || agent.ExcludeTools != nil {
		return nil, errors.New("tools and exclude_tools are unsupported by Codex")
	}
	switch options.Mode {
	case launch.WorkspaceWrite, launch.ReadOnly, launch.FullAccess:
		return json.Marshal(options)
	default:
		return nil, fmt.Errorf(
			"unsupported Codex mode %q; expected %s, %s, or %s",
			options.Mode,
			launch.WorkspaceWrite,
			launch.ReadOnly,
			launch.FullAccess,
		)
	}
}
