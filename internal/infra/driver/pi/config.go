package pi

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
)

// Pi YAML keys for installation and role options.
const (
	sessionDirKey        = "session_dir"
	appendPromptFileKey  = "append_system_prompt_file"
	managedExtensionsKey = "managed_extensions"
)

// ConfigDecoder validates Pi installation and role settings.
type ConfigDecoder struct {
	validateExtraArgs func(args []string) error // Validates backend extra arguments for the default route.
}

// ConfigDecoder supplies Pi installation and role settings to the loader.
var (
	_ config.DriverConfigDecoder  = (*ConfigDecoder)(nil)
	_ config.ManagedConfigDecoder = (*ConfigDecoder)(nil)
)

// ValidateManaged rejects blank tool entries in managed Pi tool filters.
func (*ConfigDecoder) ValidateManaged(choice policy.ManagedOrchestrator, _ policy.Backend) error {
	if tools, ok := choice.Tools.Get(); ok {
		if err := validateNonBlankToolEntries("tools", tools); err != nil {
			return err
		}
	}
	if excludeTools, ok := choice.ExcludeTools.Get(); ok {
		if err := validateNonBlankToolEntries("exclude_tools", excludeTools); err != nil {
			return err
		}
	}
	return nil
}

// validateNonBlankToolEntries ensures every configured tool name or glob pattern is non-blank.
func validateNonBlankToolEntries(field string, entries []string) error {
	for i, entry := range entries {
		if strings.TrimSpace(entry) == "" {
			return fmt.Errorf("%s[%d] must not be blank", field, i)
		}
	}
	return nil
}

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
	SessionDir        string   `json:"session_dir"`                  // Default native session storage directory.
	ManagedExtensions []string `json:"managed_extensions,omitempty"` // Explicit local extensions for managed chats only.
}

// readManagedExtensions resolves local extension paths against the daemon configuration, not the chat workspace.
func (s *backendSettings) readManagedExtensions(f fields.Fields) error {
	if err := f.Read(managedExtensionsKey, &s.ManagedExtensions); err != nil {
		return err
	}
	for i, path := range s.ManagedExtensions {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("%s[%d] must not be blank", managedExtensionsKey, i)
		}
		resolved, err := env.ResolvePath(path, f.Base())
		if err != nil {
			return fmt.Errorf("resolve %s[%d]: %w", managedExtensionsKey, i, err)
		}
		s.ManagedExtensions[i] = resolved
	}
	return nil
}

// agentSettings stores role-specific Pi options.
type agentSettings struct {
	SessionDir          string `json:"session_dir"`           // Role-level override for session storage.
	UseAgent            string `json:"use_agent"`             // Optional named Pi subagent to invoke.
	ReplaceSystemPrompt bool   `json:"replace_system_prompt"` // Replaces the native system prompt instead of appending.
}

// AuthoredType identifies this decoder in the YAML backend catalog.
func (*ConfigDecoder) AuthoredType() string {
	const authoredType = "pi"
	return authoredType
}

// DecodeBackend validates a Pi installation and resolves its native session path.
func (d *ConfigDecoder) DecodeBackend(
	f fields.Fields, backend policy.Backend, authoredProfile mo.Option[driver.ProfileKind],
) (policy.Backend, error) {
	if authoredProfile.IsSome() {
		return policy.Backend{}, fmt.Errorf("backend type %q does not support profile", d.AuthoredType())
	}
	const defaultBin = "pi"
	if backend.Bin == "" {
		backend.Bin = defaultBin
	}
	var options backendSettings
	var appendFile string
	if err := errors.Join(
		f.ReadPath(sessionDirKey, &options.SessionDir),
		options.readManagedExtensions(f),
		f.ReadPath(appendPromptFileKey, &appendFile),
		f.CheckEmpty(),
	); err != nil {
		return policy.Backend{}, err
	}
	if d.validateExtraArgs == nil {
		return policy.Backend{}, errors.New("no Pi compatibility route is configured")
	}
	if err := d.validateExtraArgs(backend.ExtraArgs); err != nil {
		return policy.Backend{}, err
	}
	if appendFile != "" {
		if _, err := fields.ReadRegularFile(appendFile); err != nil {
			return policy.Backend{}, fmt.Errorf("%s: %w", appendPromptFileKey, err)
		}
		// User arguments may end option parsing with --.
		backend.ExtraArgs = append([]string{launch.ArgAppendPrompt, appendFile}, backend.ExtraArgs...)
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
