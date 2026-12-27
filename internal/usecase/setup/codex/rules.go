package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/pkg/codexpolicy"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const (
	// profileFileSuffix is the Codex profile configuration file extension under CODEX_HOME.
	profileFileSuffix = ".config.toml"

	// profileOwnershipMarker is the required first line of Subfleet-managed Codex profile files.
	profileOwnershipMarker = "# managed by subfleet setup; do not edit manually"
)

// plannedProfileInstall holds pre-validated install state for a managed Codex profile file.
type plannedProfileInstall struct {
	path     string // path is the target *.config.toml profile path.
	original []byte // original holds the prior file bytes when the target existed.
	rendered []byte // rendered holds the newly rendered profile bytes.
	existed  bool   // existed reports whether path was already present before install.
	changed  bool   // changed reports whether rendered differs from the existing file state.
}

// plannedProfileUninstall holds pre-validated uninstall state for managed Codex profile files.
type plannedProfileUninstall struct {
	managedPaths []string // managedPaths lists discovered profiles carrying Subfleet's ownership marker.
	targetPath   string   // targetPath is the configured profile path validated for foreign-file conflicts.
}

// hookKeyShift records one surviving non-Subfleet hook whose key changed after removing Subfleet hooks.
type hookKeyShift struct {
	oldKey string // oldKey is the hook's key before Subfleet hooks changed.
	newKey string // newKey is the hook's key after Subfleet hooks changed.
}

// buildDesiredMCPConfig returns the desired [mcp_servers.subfleet] specification for Codex.
func (s *Service) buildDesiredMCPConfig(binaryPath string, daemon setupuc.Daemon) MCPServerSpec {
	return MCPServerSpec{
		Command:        binaryPath,
		Args:           daemon.MCPArgs(mcpCommandArg, managedByHooksFlag),
		EnvVars:        []string{s.sessionIDEnv},
		ToolTimeoutSec: mcpToolTimeoutSec,
	}
}

// sessionStartSubcmd returns the token-bounded subcommand prefix matching Subfleet Codex SessionStart hooks.
func (*Service) sessionStartSubcmd() string {
	return " " + hookSubcommand + " " + client.Codex + " " + client.EventSessionStart
}

// postToolSubcmd returns the token-bounded subcommand prefix matching Subfleet Codex PostToolUse hooks.
func (*Service) postToolSubcmd() string {
	return " " + hookSubcommand + " " + client.Codex + " " + client.EventPostTool
}

// preToolSubcmd returns the token-bounded subcommand prefix matching Subfleet Codex PreToolUse hooks.
func (*Service) preToolSubcmd() string {
	return " " + hookSubcommand + " " + client.Codex + " " + client.EventPreTool
}

// buildHooksInstallSpec returns the desired Subfleet hook definitions for Codex hooks.json.
func (s *Service) buildHooksInstallSpec(binaryPath string, daemon setupuc.Daemon) HooksSpec {
	return HooksSpec{
		Events: []HookEventSpec{
			{
				EventKey:    eventKeySessionStart,
				MatchSubcmd: s.sessionStartSubcmd(),
				Group: HookGroupSpec{
					Matcher: "",
					Hooks: []HookCommandSpec{
						{
							BinaryPath: binaryPath,
							Args: daemon.HookArgs(
								hookSubcommand,
								client.Codex,
								client.EventSessionStart,
								managedByHooksFlag,
							),
							Timeout:                hookTimeoutSeconds,
							AdditionalContextLimit: mo.Some(sessionStartAdditionalLimit),
						},
					},
				},
			},
			{
				EventKey:    eventKeyPostToolUse,
				MatchSubcmd: s.postToolSubcmd(),
				Group: HookGroupSpec{
					Matcher: postToolMatcher,
					Hooks: []HookCommandSpec{
						{
							BinaryPath: binaryPath,
							Args: daemon.HookArgs(
								hookSubcommand,
								client.Codex,
								client.EventPostTool,
							),
							Timeout:                hookTimeoutSeconds,
							AdditionalContextLimit: mo.None[int](),
						},
					},
				},
			},
			{
				EventKey:    eventKeyPreToolUse,
				MatchSubcmd: s.preToolSubcmd(),
				Group: HookGroupSpec{
					Matcher: codexpolicy.Matcher(),
					Hooks: []HookCommandSpec{
						{
							BinaryPath: binaryPath,
							Args: daemon.HookArgs(
								hookSubcommand,
								client.Codex,
								client.EventPreTool,
							),
							Timeout:                hookTimeoutSeconds,
							AdditionalContextLimit: mo.None[int](),
						},
					},
				},
			},
		},
	}
}

// buildHooksUninstallSpec returns the event keys and subcommand matchers used to remove Subfleet hooks.
func (s *Service) buildHooksUninstallSpec() HooksSpec {
	return HooksSpec{
		Events: []HookEventSpec{
			{
				EventKey:    eventKeySessionStart,
				MatchSubcmd: s.sessionStartSubcmd(),
				Group:       HookGroupSpec{},
			},
			{
				EventKey:    eventKeyPostToolUse,
				MatchSubcmd: s.postToolSubcmd(),
				Group:       HookGroupSpec{},
			},
			{
				EventKey:    eventKeyPreToolUse,
				MatchSubcmd: s.preToolSubcmd(),
				Group:       HookGroupSpec{},
			},
		},
	}
}

// prepareProfileInstall validates profile name and target ownership, and renders profile bytes before any writes.
func (s *Service) prepareProfileInstall(configDir string, opts setupuc.Options) (plannedProfileInstall, error) {
	name := resolveTargetProfileName(opts)
	if err := validateProfileName(name); err != nil {
		return plannedProfileInstall{}, err
	}

	settings := Settings{
		SandboxMode:    mo.None[string](),
		ApprovalPolicy: mo.None[string](),
		WebSearch:      mo.None[string](),
		ShellTool:      mo.None[bool](),
	}
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		decoded, err := s.store.DecodeSettings(agent.ClientSettings)
		if err != nil {
			return plannedProfileInstall{}, err
		}
		settings = decoded
	}

	target := profilePath(configDir, name)
	original, existed, err := s.inspectOwnedProfileTarget(target)
	if err != nil {
		return plannedProfileInstall{}, err
	}
	rendered, err := s.store.RenderProfile(ProfileSpec{
		OwnershipMarker: profileOwnershipMarker,
		Settings:        settings,
	})
	if err != nil {
		return plannedProfileInstall{}, err
	}
	return plannedProfileInstall{
		path:     target,
		original: original,
		rendered: rendered,
		existed:  existed,
		changed:  !existed || !bytes.Equal(original, rendered),
	}, nil
}

// prepareProfileUninstall validates the configured target and discovers all ownership-marked *.config.toml files.
func (s *Service) prepareProfileUninstall(configDir string, opts setupuc.Options) (plannedProfileUninstall, error) {
	name := resolveTargetProfileName(opts)
	if err := validateProfileName(name); err != nil {
		return plannedProfileUninstall{}, err
	}
	target := profilePath(configDir, name)
	if _, _, err := s.inspectOwnedProfileTarget(target); err != nil {
		return plannedProfileUninstall{}, err
	}
	candidates, err := s.store.ListProfileFiles(configDir)
	if err != nil {
		return plannedProfileUninstall{}, err
	}
	var managedPaths []string
	for _, candidate := range candidates {
		if hasOwnershipMarker(candidate.Content) {
			managedPaths = append(managedPaths, candidate.Path)
		}
	}
	return plannedProfileUninstall{
		managedPaths: managedPaths,
		targetPath:   target,
	}, nil
}

// inspectOwnedProfileTarget verifies that target either does not exist or is a Subfleet-managed regular file.
func (s *Service) inspectOwnedProfileTarget(target string) (data []byte, existed bool, err error) {
	state, err := s.store.InspectFile(target)
	if err != nil {
		return nil, false, err
	}
	if !state.Exists {
		return nil, false, nil
	}
	if !state.Regular {
		return nil, false, fmt.Errorf(
			"codex profile %s is not a regular file managed by Subfleet; remove or rename it, "+
				"or set a different orchestrator.agent_name",
			target,
		)
	}
	if !hasOwnershipMarker(state.Content) {
		return nil, false, fmt.Errorf(
			"codex profile %s exists and is not managed by Subfleet; remove or rename it, "+
				"or set a different orchestrator.agent_name",
			target,
		)
	}
	return state.Content, true, nil
}

// resolveTargetProfileName returns the configured orchestrator agent name or the default agent name.
func resolveTargetProfileName(opts setupuc.Options) string {
	if agent, ok := opts.OrchestratorAgent.Get(); ok && strings.TrimSpace(agent.Name) != "" {
		return agent.Name
	}
	return domainconfig.DefaultOrchestratorAgentName
}

// validateProfileName verifies name matches Codex's --profile plain ASCII rule (^[A-Za-z0-9_-]+$).
func validateProfileName(name string) error {
	if name == "" {
		return errors.New("codex profile name must not be empty")
	}
	for i := range len(name) {
		ch := name[i]
		isAlpha := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')
		isDigit := ch >= '0' && ch <= '9'
		isAllowedPunct := ch == '_' || ch == '-'
		if !isAlpha && !isDigit && !isAllowedPunct {
			return fmt.Errorf(
				"invalid codex profile name %q: must contain only ASCII letters, digits, '_' or '-'",
				name,
			)
		}
	}
	return nil
}

// profilePath returns the target path for a named Codex profile under configDir.
func profilePath(configDir, name string) string {
	return filepath.Join(configDir, name+profileFileSuffix)
}

// hasOwnershipMarker reports whether content starts with the exact Subfleet setup ownership marker line.
func hasOwnershipMarker(content []byte) bool {
	firstLine, _, _ := strings.Cut(string(content), "\n")
	return strings.TrimSuffix(firstLine, "\r") == profileOwnershipMarker
}

// buildInstallEdits constructs the minimal collision-free config/batchWrite edit set for install.
func (s *Service) buildInstallEdits(
	cfgSnap ConfigSnapshot,
	desiredMCP MCPServerSpec,
	preHooks, postHooks []HookEntry,
) ([]ConfigEdit, error) {
	stateEdits, err := s.buildInstallHooksStateEdits(cfgSnap, preHooks, postHooks, false)
	if err != nil {
		return nil, err
	}

	var edits []ConfigEdit
	if !cfgSnap.MatchesDesiredMCP {
		edits = append(edits, ConfigEdit{
			Kind:        ConfigEditSetMCP,
			HookKey:     "",
			MCP:         mo.Some(desiredMCP),
			TrustedHash: "",
			HookState:   HookStateEntry{},
		})
	}
	return append(edits, stateEdits...), nil
}

// buildInstallHooksStateEdits computes collision-free trust writes, stale deletes, and shifted third-party re-keys.
func (s *Service) buildInstallHooksStateEdits(
	cfgSnap ConfigSnapshot,
	preHooks, postHooks []HookEntry,
	dryRun bool,
) ([]ConfigEdit, error) {
	preSubfleetKeys, shifts, err := s.collectHookKeyShifts(preHooks, postHooks)
	if err != nil {
		return nil, err
	}

	desired := make(map[string]ConfigEdit)
	for key := range preSubfleetKeys {
		if _, persisted := cfgSnap.HooksState[key]; persisted {
			desired[key] = deleteHookStateEdit(key)
		}
	}

	shiftedOldKeys := make(map[string]struct{}, len(shifts))
	for _, shift := range shifts {
		shiftedOldKeys[shift.oldKey] = struct{}{}
		if _, persisted := cfgSnap.HooksState[shift.oldKey]; persisted {
			desired[shift.oldKey] = deleteHookStateEdit(shift.oldKey)
		}
	}
	for _, shift := range shifts {
		if entry, persisted := cfgSnap.HooksState[shift.oldKey]; persisted {
			desired[shift.newKey] = setHookStateEdit(shift.newKey, entry)
		}
	}

	postSubfleetHooks := s.filterSubfleetHooks(postHooks)
	for i := range postSubfleetHooks {
		h := &postSubfleetHooks[i]
		_, shiftedOut := shiftedOldKeys[h.Key]
		alreadyTrusted := h.Trusted && h.Enabled
		if dryRun {
			alreadyTrusted = cfgSnap.IsHookTrusted(h.Key, h.CurrentHash)
		}
		if !shiftedOut && alreadyTrusted {
			delete(desired, h.Key)
			continue
		}
		desired[h.Key] = ConfigEdit{
			Kind:        ConfigEditSetHookTrust,
			HookKey:     h.Key,
			MCP:         mo.None[MCPServerSpec](),
			TrustedHash: h.CurrentHash,
			HookState:   HookStateEntry{},
		}
	}

	if len(desired) == 0 {
		return nil, nil
	}
	edits := make([]ConfigEdit, 0, len(desired))
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		edits = append(edits, desired[key])
	}
	return edits, nil
}

// setHookStateEdit returns a ConfigEdit writing a preserved third-party hooks.state entry under key.
func setHookStateEdit(key string, entry HookStateEntry) ConfigEdit {
	return ConfigEdit{
		Kind:        ConfigEditSetHookState,
		HookKey:     key,
		MCP:         mo.None[MCPServerSpec](),
		TrustedHash: "",
		HookState:   entry,
	}
}

// deleteHookStateEdit returns a ConfigEdit removing key from [hooks.state].
func deleteHookStateEdit(key string) ConfigEdit {
	return ConfigEdit{
		Kind:        ConfigEditDeleteHookState,
		HookKey:     key,
		MCP:         mo.None[MCPServerSpec](),
		TrustedHash: "",
		HookState:   HookStateEntry{},
	}
}

// computeUninstallConfigEdits builds config/batchWrite edits for MCP removal and hooks.state cleanup/re-keying.
func (s *Service) computeUninstallConfigEdits(
	ctx context.Context,
	session RPCSession,
	configDir string,
	cfgSnap ConfigSnapshot,
	hooksChanged bool,
	beforeHooks []HookEntry,
) ([]ConfigEdit, error) {
	var edits []ConfigEdit
	if cfgSnap.HasMCP {
		edits = append(edits, ConfigEdit{
			Kind:        ConfigEditDeleteMCP,
			HookKey:     "",
			MCP:         mo.None[MCPServerSpec](),
			TrustedHash: "",
			HookState:   HookStateEntry{},
		})
	}
	if !hooksChanged || len(cfgSnap.HooksState) == 0 {
		return edits, nil
	}
	afterHooks, err := session.HooksList(ctx, configDir)
	if err != nil {
		return nil, err
	}
	stateEdits, err := s.buildUninstallHooksStateEdits(beforeHooks, afterHooks, cfgSnap.HooksState)
	if err != nil {
		return nil, err
	}
	return append(edits, stateEdits...), nil
}

// buildUninstallHooksStateEdits computes collision-free hooks.state deletes and shifted third-party re-keys.
func (s *Service) buildUninstallHooksStateEdits(
	before, after []HookEntry,
	persisted map[string]HookStateEntry,
) ([]ConfigEdit, error) {
	removedSubfleet, shifts, err := s.collectHookKeyShifts(before, after)
	if err != nil {
		return nil, err
	}

	desired := make(map[string]mo.Option[HookStateEntry])
	for k := range removedSubfleet {
		if _, ok := persisted[k]; ok {
			desired[k] = mo.None[HookStateEntry]()
		}
	}
	for _, shift := range shifts {
		if _, ok := persisted[shift.oldKey]; ok {
			desired[shift.oldKey] = mo.None[HookStateEntry]()
		}
	}
	for _, shift := range shifts {
		if entry, ok := persisted[shift.oldKey]; ok {
			desired[shift.newKey] = mo.Some(entry)
		}
	}

	if len(desired) == 0 {
		return nil, nil
	}
	edits := make([]ConfigEdit, 0, len(desired))
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		if entry, hasEntry := desired[key].Get(); hasEntry {
			edits = append(edits, setHookStateEdit(key, entry))
			continue
		}
		edits = append(edits, deleteHookStateEdit(key))
	}
	return edits, nil
}

// collectHookKeyShifts identifies removed Subfleet keys and surviving non-Subfleet hook key shifts per event.
func (s *Service) collectHookKeyShifts(before, after []HookEntry) (
	removedSubfleet map[string]struct{},
	shifts []hookKeyShift,
	err error,
) {
	removedSubfleet = make(map[string]struct{})
	beforeOther := make(map[string][]HookEntry)
	for i := range before {
		h := &before[i]
		if s.isSubfleetCommand(h.Command) {
			removedSubfleet[h.Key] = struct{}{}
			continue
		}
		beforeOther[h.EventName] = append(beforeOther[h.EventName], *h)
	}

	afterOther := make(map[string][]HookEntry)
	for i := range after {
		h := &after[i]
		if s.isSubfleetCommand(h.Command) {
			continue
		}
		afterOther[h.EventName] = append(afterOther[h.EventName], *h)
	}

	for event, beforeList := range beforeOther {
		afterList := afterOther[event]
		if len(beforeList) != len(afterList) {
			return nil, nil, fmt.Errorf(
				"unexpected non-Subfleet hook count change for %s: before=%d after=%d",
				event, len(beforeList), len(afterList),
			)
		}
		for i := range beforeList {
			if beforeList[i].Key != afterList[i].Key {
				shifts = append(shifts, hookKeyShift{
					oldKey: beforeList[i].Key,
					newKey: afterList[i].Key,
				})
			}
		}
	}
	return removedSubfleet, shifts, nil
}

// filterSubfleetHooks returns hook entries whose commands belong to Subfleet.
func (s *Service) filterSubfleetHooks(hooks []HookEntry) []HookEntry {
	var out []HookEntry
	for i := range hooks {
		if s.isSubfleetCommand(hooks[i].Command) {
			out = append(out, hooks[i])
		}
	}
	return out
}

// remapHookEntries maps hooks/list keys produced under tmpDir onto canonical target hooks.json path.
func remapHookEntries(entries []HookEntry, tmpDir, canonTmpDir, canonHooksPath string) []HookEntry {
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)
	canonTmpHooksPath := filepath.Join(canonTmpDir, hooksConfigFileName)
	out := make([]HookEntry, len(entries))
	for i := range entries {
		mapped := entries[i]
		suffix := extractHookKeySuffix(mapped.Key, mapped.SourcePath, canonTmpHooksPath, tmpHooksPath)
		mapped.Key = canonHooksPath + suffix
		mapped.SourcePath = canonHooksPath
		out[i] = mapped
	}
	return out
}

// extractHookKeySuffix strips the leading hooks.json path prefix from a Codex hook key.
func extractHookKeySuffix(key string, prefixes ...string) string {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(key, prefix) {
			return strings.TrimPrefix(key, prefix)
		}
	}
	return key
}

// isSubfleetCommand reports whether command invokes a Subfleet Codex hook subcommand.
func (s *Service) isSubfleetCommand(command string) bool {
	return setupuc.HookSubcommand(s.sessionStartSubcmd()).Matches(command) ||
		setupuc.HookSubcommand(s.postToolSubcmd()).Matches(command) ||
		setupuc.HookSubcommand(s.preToolSubcmd()).Matches(command)
}

// installAction returns create, update, or unchanged for an install operation.
func installAction(existed, changed bool) setupuc.ActionKind {
	if !changed {
		return setupuc.ActionUnchanged
	}
	if !existed {
		return setupuc.ActionCreate
	}
	return setupuc.ActionUpdate
}

// uninstallFileAction returns update or unchanged for a shared file modified during uninstall.
func uninstallFileAction(changed bool) setupuc.ActionKind {
	if changed {
		return setupuc.ActionUpdate
	}
	return setupuc.ActionUnchanged
}

// uninstallUnchangedActions builds unchanged actions for all three Codex setup targets.
func uninstallUnchangedActions(configPath, hooksPath, profileTarget string) []setupuc.Action {
	return []setupuc.Action{
		{Kind: setupuc.ActionUnchanged, Path: configPath},
		{Kind: setupuc.ActionUnchanged, Path: hooksPath},
		{Kind: setupuc.ActionUnchanged, Path: profileTarget},
	}
}

// profileUninstallActions builds remove actions for managed profiles or unchanged for targetPath.
func profileUninstallActions(plan plannedProfileUninstall) []setupuc.Action {
	if len(plan.managedPaths) == 0 {
		return []setupuc.Action{{Kind: setupuc.ActionUnchanged, Path: plan.targetPath}}
	}
	actions := make([]setupuc.Action, 0, len(plan.managedPaths))
	for _, path := range plan.managedPaths {
		actions = append(actions, setupuc.Action{
			Kind: setupuc.ActionRemove,
			Path: path,
		})
	}
	return actions
}
