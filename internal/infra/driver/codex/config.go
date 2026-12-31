package codex

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
)

// ConfigDecoder validates Codex installation and role settings.
type ConfigDecoder struct {
	// validateExtraArgs enforces route-specific extra_args rules for the default compatibility route.
	validateExtraArgs func(args []string) error
}

// ConfigDecoder supplies Codex installation and role settings to the loader.
var (
	_ config.DriverConfigDecoder  = (*ConfigDecoder)(nil)
	_ config.ManagedConfigDecoder = (*ConfigDecoder)(nil)
)

// ValidateManaged rejects tool filters that Codex does not support per session.
func (*ConfigDecoder) ValidateManaged(choice policy.ManagedOrchestrator, _ policy.Backend) error {
	return validateToolFilters(choice.Tools.IsPresent() || choice.ExcludeTools.IsPresent())
}

// NewConfigDecoder constructs the stateless Codex configuration decoder.
func NewConfigDecoder() *ConfigDecoder {
	return newConfigDecoderWithCompatibility(defaultCompatibility(""))
}

// newConfigDecoderWithCompatibility constructs a Codex configuration decoder using the given compatibility table.
func newConfigDecoderWithCompatibility(compatibility compat.Compatibility[operations]) *ConfigDecoder {
	ops, ok := compatibility.Default()
	if !ok {
		return &ConfigDecoder{validateExtraArgs: nil}
	}
	return &ConfigDecoder{validateExtraArgs: ops.validateExtraArgs}
}

// AuthoredType identifies this decoder in the YAML backend catalog.
func (*ConfigDecoder) AuthoredType() string {
	const authoredType = "codex"
	return authoredType
}

// DecodeBackend validates a Codex installation and resolves its native directory.
func (d *ConfigDecoder) DecodeBackend(
	f fields.Fields, backend policy.Backend, authoredProfile mo.Option[driver.ProfileKind],
) (policy.Backend, error) {
	if authoredProfile.IsSome() {
		return policy.Backend{}, fmt.Errorf("backend type %q does not support profile", d.AuthoredType())
	}
	const (
		defaultBin = "codex"
		homeKey    = "codex_home"
	)
	if backend.Bin == "" {
		backend.Bin = defaultBin
	}
	var options launch.BackendSettings
	if err := errors.Join(f.ReadPath(homeKey, &options.Home), f.CheckEmpty()); err != nil {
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
func (*ConfigDecoder) DecodeAgent(f fields.Fields, agent policy.Agent, _ policy.Backend) ([]byte, error) {
	const modeKey = "mode"
	options := launch.AgentSettings{Mode: launch.WorkspaceWrite}
	if err := errors.Join(f.Read(modeKey, &options.Mode), f.CheckEmpty()); err != nil {
		return nil, err
	}
	if err := validateToolFilters(agent.Tools != nil || agent.ExcludeTools != nil); err != nil {
		return nil, err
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

// validateToolFilters rejects configured tool allowlists or denylists for Codex launches.
func validateToolFilters(hasFilters bool) error {
	if hasFilters {
		return errors.New("tools and exclude_tools are unsupported by Codex")
	}
	return nil
}
