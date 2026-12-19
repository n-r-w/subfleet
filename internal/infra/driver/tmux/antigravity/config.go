package antigravity

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"

	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/launch"
)

// Configuration field keys decoded from Antigravity backend and agent YAML.
const (
	dataDirKey   = "data_dir"
	agentsDirKey = "agents_dir"
	useAgentKey  = "use_agent"
	modeKey      = "mode"
)

// backendSettings stores decoded Antigravity terminal backend paths in LaunchContext.BackendSettings.
type backendSettings struct {
	DataDir   string `json:"data_dir"`   // DataDir is the absolute path to Antigravity's data directory.
	AgentsDir string `json:"agents_dir"` // AgentsDir is the absolute directory for managed agent definitions.
}

// roleSettings stores decoded Antigravity terminal role selections in LaunchContext.RoleSettings.
type roleSettings struct {
	UseAgent string `json:"use_agent,omitempty"` // UseAgent names a pre-existing native agent definition.
	Mode     string `json:"mode,omitempty"`      // Mode selects the interactive Antigravity CLI mode.
}

// DecodeBackend validates Antigravity backend settings, resolves defaults, and checks extra_args.
func (p profile) DecodeBackend(fields configfields.Fields, backend policy.Backend) (tmux.BackendConfig, error) {
	opts := backendSettings{
		DataDir:   defaultDataDir,
		AgentsDir: defaultAgentsDir,
	}
	if err := errors.Join(
		fields.ReadPath(dataDirKey, &opts.DataDir),
		fields.ReadPath(agentsDirKey, &opts.AgentsDir),
		fields.CheckEmpty(),
	); err != nil {
		return tmux.BackendConfig{}, err
	}
	if opts.DataDir == "" || opts.AgentsDir == "" {
		return tmux.BackendConfig{}, errors.New("data_dir and agents_dir must not be empty")
	}
	if err := p.validateExtraArgs(backend.ExtraArgs, false); err != nil {
		return tmux.BackendConfig{}, err
	}
	bin := backend.Bin
	if bin == "" {
		bin = defaultBin
	}
	data, err := json.Marshal(opts)
	if err != nil {
		return tmux.BackendConfig{}, fmt.Errorf("encode Antigravity terminal backend settings: %w", err)
	}
	return tmux.BackendConfig{
		Bin:      bin,
		Settings: data,
	}, nil
}

// DecodeAgent validates Antigravity terminal role options and mutually exclusive input sources.
func (p profile) DecodeAgent(
	fields configfields.Fields, agent policy.Agent, backend policy.Backend,
) ([]byte, error) {
	var opts roleSettings
	if err := errors.Join(
		fields.Read(useAgentKey, &opts.UseAgent),
		fields.Read(modeKey, &opts.Mode),
		fields.CheckEmpty(),
	); err != nil {
		return nil, err
	}
	generated := p.NeedsManagedDefinition(agent)
	if opts.UseAgent != "" && generated {
		return nil, errors.New(
			"use_agent cannot be combined with instructions, instructions_file, tools or exclude_tools",
		)
	}
	if err := p.validateExtraArgs(backend.ExtraArgs, generated || opts.UseAgent != ""); err != nil {
		return nil, err
	}
	return json.Marshal(opts)
}

// ValidateLaunch checks decoded Antigravity paths, extra_args, and argument construction.
func (p profile) ValidateLaunch(ctx tmux.LaunchContext) error {
	bOpts, err := decodeBackendSettings(ctx.BackendSettings)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(bOpts.DataDir) || !filepath.IsAbs(bOpts.AgentsDir) {
		return errors.New("saved Antigravity terminal launch contains a nonabsolute path")
	}
	rOpts, err := decodeRoleSettings(ctx.RoleSettings)
	if err != nil {
		return err
	}
	selectedAgent := resolveAgent(ctx.ManagedAgent, rOpts.UseAgent)
	if argErr := p.validateExtraArgs(ctx.ExtraArgs, selectedAgent != ""); argErr != nil {
		return argErr
	}
	_, err = p.arguments(launch.ArgsInput{
		CWD:       ctx.CWD,
		LogPath:   "",
		BackendID: ctx.BackendID,
		Model:     ctx.Model,
		Effort:    ctx.Effort,
		Mode:      rOpts.Mode,
		Agent:     selectedAgent,
		ExtraArgs: ctx.ExtraArgs,
	})
	return err
}

// SavedSelections extracts original Antigravity agent, model, and thinking selections from an immutable launch context.
func (p profile) SavedSelections(ctx tmux.LaunchContext) driver.LaunchSelection {
	rOpts, _ := decodeRoleSettings(ctx.RoleSettings)
	selectedAgent := resolveAgent(ctx.ManagedAgent, rOpts.UseAgent)
	sel := p.selections(selectedAgent, ctx.Model, ctx.Effort, ctx.ExtraArgs)
	if ctx.ManagedAgent != "" {
		sel.BackendAgent = ""
	}
	return sel
}

// NeedsManagedDefinition reports whether the role requires a materialized Antigravity .md agent definition.
func (profile) NeedsManagedDefinition(agent policy.Agent) bool {
	return agent.Instructions != "" || agent.InstructionsFile != "" || agent.Tools != nil || agent.ExcludeTools != nil
}

// AgentsDir extracts the resolved Antigravity agents directory from opaque backend settings.
func (profile) AgentsDir(raw []byte) (string, error) {
	opts, err := decodeBackendSettings(raw)
	if err != nil {
		return "", err
	}
	if opts.AgentsDir == "" {
		return "", errors.New("antigravity terminal backend settings have empty agents_dir")
	}
	return opts.AgentsDir, nil
}

// AgentNames returns native Antigravity agent names referenced by role settings or extra_args.
func (p profile) AgentNames(rawRole []byte, extraArgs []string) []string {
	opts, _ := decodeRoleSettings(rawRole)
	return p.agentNames(opts.UseAgent, extraArgs)
}

// decodeBackendSettings unmarshals Antigravity backend settings from opaque JSON bytes.
func decodeBackendSettings(raw []byte) (backendSettings, error) {
	if len(raw) == 0 {
		return backendSettings{}, errors.New("missing Antigravity terminal backend settings")
	}
	var opts backendSettings
	if err := json.Unmarshal(raw, &opts); err != nil {
		return backendSettings{}, fmt.Errorf("decode Antigravity terminal backend settings: %w", err)
	}
	return opts, nil
}

// decodeRoleSettings unmarshals optional Antigravity role settings from opaque JSON bytes.
func decodeRoleSettings(raw []byte) (roleSettings, error) {
	if len(raw) == 0 {
		return roleSettings{
			UseAgent: "",
			Mode:     "",
		}, nil
	}
	var opts roleSettings
	if err := json.Unmarshal(raw, &opts); err != nil {
		return roleSettings{}, fmt.Errorf("decode Antigravity terminal role settings: %w", err)
	}
	return opts, nil
}

// resolveAgent prefers a materialized managed agent over an authored use_agent selection.
func resolveAgent(managedAgent, useAgent string) string {
	if managedAgent != "" {
		return managedAgent
	}
	return useAgent
}
