package acp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"

	"github.com/n-r-w/subfleet/internal/config"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// ConfigDecoder validates ACP backend and role YAML blocks using registered profiles.
type ConfigDecoder struct {
	profiles map[driver.ProfileKind]ProfileRegistration
}

var _ config.DriverConfigDecoder = (*ConfigDecoder)(nil)

// NewConfigDecoder constructs a config decoder backed by the registered ACP profiles.
func NewConfigDecoder(profiles map[driver.ProfileKind]ProfileRegistration) *ConfigDecoder {
	return &ConfigDecoder{profiles: maps.Clone(profiles)}
}

// agentSettings is the opaque JSON stored in policy.Agent.Settings for ACP roles.
type agentSettings struct {
	Mode            string `json:"mode,omitempty"`
	ProfileSettings []byte `json:"profile_settings,omitempty"`
}

// backendSettings stores shared startup settings alongside profile-specific backend settings.
type backendSettings struct {
	StartupRetry    startupRetrySettings `json:"startup_retry"`
	ProfileSettings jsontext.Value       `json:",embed"`
}

// DecodeBackend decodes profile-supported ACP startup settings and delegates remaining keys to the profile.
func (d *ConfigDecoder) DecodeBackend(fields config.Fields, backend policy.Backend) (policy.Backend, error) {
	reg, err := d.lookupProfile(backend.Profile)
	if err != nil {
		return policy.Backend{}, err
	}
	_, supportsStartupRetry := reg.Profile.(ModelCatalogStartupProfile)
	var retry startupRetrySettings
	if supportsStartupRetry {
		retry, err = decodeStartupRetry(fields)
		if err != nil {
			return policy.Backend{}, err
		}
	}
	decoded, err := reg.Profile.DecodeBackend(fields, backend)
	if err != nil {
		return policy.Backend{}, err
	}
	backend.Bin = decoded.Bin
	if !supportsStartupRetry {
		backend.Settings = decoded.Settings
		return backend, nil
	}
	encoded, err := json.Marshal(backendSettings{
		StartupRetry:    retry,
		ProfileSettings: jsontext.Value(decoded.Settings),
	})
	if err != nil {
		return policy.Backend{}, fmt.Errorf("encode ACP backend settings: %w", err)
	}
	backend.Settings = encoded
	return backend, nil
}

// DecodeAgent validates ACP role options through the backend's registered profile.
func (d *ConfigDecoder) DecodeAgent(
	fields config.Fields, agent policy.Agent, backend policy.Backend,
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
