package acp

import (
	"encoding/json/v2"
	"fmt"
	"maps"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// ConfigDecoder validates ACP backend and role YAML blocks using registered profiles.
type ConfigDecoder struct {
	profiles map[driver.ProfileKind]ProfileRegistration
}

var (
	_ config.DriverConfigDecoder  = (*ConfigDecoder)(nil)
	_ config.ManagedConfigDecoder = (*ConfigDecoder)(nil)
)

// ValidateManaged delegates managed orchestrator validation to the backend's registered profile.
func (d *ConfigDecoder) ValidateManaged(choice policy.ManagedOrchestrator, backend policy.Backend) error {
	reg, err := d.lookupProfile(backend.Profile)
	if err != nil {
		return err
	}
	return reg.Profile.ValidateManaged(choice, backend)
}

// NewConfigDecoder constructs a config decoder backed by the registered ACP profiles.
func NewConfigDecoder(profiles map[driver.ProfileKind]ProfileRegistration) *ConfigDecoder {
	return &ConfigDecoder{profiles: maps.Clone(profiles)}
}

// agentSettings is the opaque JSON stored in policy.Agent.Settings for ACP roles.
type agentSettings struct {
	// Mode is the optional opaque ACP session mode string.
	Mode string `json:"mode,omitempty"`
	// ProfileSettings carries profile-specific role configuration bytes.
	ProfileSettings []byte `json:"profile_settings,omitempty"`
}

// AuthoredType identifies this decoder in the YAML backend catalog.
func (*ConfigDecoder) AuthoredType() string {
	const authoredType = "acp"
	return authoredType
}

// DecodeBackend delegates backend YAML decoding and default resolution to the selected profile.
func (d *ConfigDecoder) DecodeBackend(
	fields configfields.Fields, backend policy.Backend, authoredProfile mo.Option[driver.ProfileKind],
) (policy.Backend, error) {
	backend.Profile = authoredProfile.OrElse(driver.Generic)
	reg, err := d.lookupProfile(backend.Profile)
	if err != nil {
		return policy.Backend{}, err
	}
	decoded, err := reg.Profile.DecodeBackend(fields, backend)
	if err != nil {
		return policy.Backend{}, err
	}
	backend.Bin = decoded.Bin
	backend.Settings = decoded.Settings
	return backend, nil
}

// DecodeAgent validates ACP role options through the backend's registered profile.
func (d *ConfigDecoder) DecodeAgent(
	fields configfields.Fields, agent policy.Agent, backend policy.Backend,
) ([]byte, error) {
	reg, err := d.lookupProfile(backend.Profile)
	if err != nil {
		return nil, err
	}
	mode, profileSettings, err := reg.Profile.DecodeAgent(fields, agent, backend)
	if err != nil {
		return nil, err
	}
	return json.Marshal(agentSettings{
		Mode:            mode,
		ProfileSettings: profileSettings,
	})
}

// lookupProfile returns the registered profile or an explicit unknown-profile error.
func (d *ConfigDecoder) lookupProfile(kind driver.ProfileKind) (ProfileRegistration, error) {
	reg, ok := d.profiles[kind]
	if !ok || reg.Profile == nil {
		return ProfileRegistration{}, fmt.Errorf("unknown ACP profile %q", kind)
	}
	return reg, nil
}
