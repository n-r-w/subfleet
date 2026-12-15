package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const (
	// Setup action labels reported in output and dry-run previews.
	actionCreate    = "create"
	actionUpdate    = "update"
	actionRemove    = "remove"
	actionUnchanged = "unchanged"
	dryRunSuffix    = " (dry-run)"
)

// runSetup dispatches Codex install or uninstall in dry-run or live mode.
func (a *Adapter) runSetup(ctx context.Context, opts setup.Options, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	configDir, err := resolveConfigDir(opts.ConfigDir)
	if err != nil {
		return err
	}
	if opts.Uninstall {
		return a.runUninstall(ctx, configDir, opts, out)
	}
	return a.runInstall(ctx, configDir, opts, out)
}

// runInstall performs local pre-flight validation, plans files, and applies or previews Codex setup.
func (a *Adapter) runInstall(ctx context.Context, configDir string, opts setup.Options, out io.Writer) error {
	binaryPath := strings.TrimSpace(opts.BinaryPath)
	if binaryPath == "" {
		return errors.New("subfleet binary path is required")
	}

	profilePlan, err := prepareProfileInstall(configDir, opts)
	if err != nil {
		return err
	}

	configPath := filepath.Join(configDir, configFileName)
	cfgSnap, err := readCodexConfig(configPath)
	if err != nil {
		return err
	}

	hooksPath := filepath.Join(configDir, hooksConfigFileName)
	hooksOrig, hooksExisted, err := readHooksFile(hooksPath)
	if err != nil {
		return err
	}
	hooksPlan, err := planHooksInstall(hooksOrig, hooksExisted, binaryPath)
	if err != nil {
		return err
	}
	hooksPlan.path = hooksPath

	desiredMCP := buildDesiredMCPConfig(binaryPath)
	if opts.DryRun {
		return a.runInstallDryRun(ctx, configDir, configPath, cfgSnap, hooksPlan, profilePlan, desiredMCP, out)
	}

	if mkdirErr := os.MkdirAll(configDir, configDirPerm); mkdirErr != nil {
		return fmt.Errorf("create directory %s: %w", configDir, mkdirErr)
	}

	configUpdated, err := a.applyInstallRPCAndHooks(ctx, configDir, cfgSnap, hooksPlan, desiredMCP)
	if err != nil {
		return err
	}

	if profilePlan.changed {
		if writeErr := atomicWriteFile(profilePlan.path, profilePlan.rendered); writeErr != nil {
			return writeErr
		}
	}

	reportAction(out, configPath, installAction(cfgSnap.existed, configUpdated), false)
	reportAction(out, hooksPath, installAction(hooksPlan.existed, hooksPlan.changed), false)
	reportAction(out, profilePlan.path, installAction(profilePlan.existed, profilePlan.changed), false)
	return nil
}

// applyInstallRPCAndHooks writes hooks.json and applies minimal config/batchWrite edits via app-server.
func (a *Adapter) applyInstallRPCAndHooks(
	ctx context.Context,
	configDir string,
	cfgSnap codexConfigSnapshot,
	hooksPlan plannedHooksFile,
	desiredMCP mcpServerConfig,
) (bool, error) {
	client, err := startRPCClient(ctx, a.codexBinary, configDir)
	if err != nil {
		return false, err
	}
	defer client.close()

	preHooks, err := client.hooksList(ctx, configDir)
	if err != nil {
		return false, err
	}
	preSubfleetKeys := collectSubfleetKeys(preHooks)

	if hooksPlan.changed {
		if writeErr := atomicWriteFile(hooksPlan.path, hooksPlan.updated); writeErr != nil {
			return false, writeErr
		}
	}

	postHooks, err := client.hooksList(ctx, configDir)
	if err != nil {
		return false, err
	}
	postSubfleetHooks := filterSubfleetHooks(postHooks)
	if len(postSubfleetHooks) == 0 {
		return false, fmt.Errorf("codex app-server returned no Subfleet user hooks after writing %s", hooksPlan.path)
	}

	edits := buildInstallEdits(cfgSnap, desiredMCP, preSubfleetKeys, postSubfleetHooks)
	if len(edits) > 0 {
		if writeErr := client.configBatchWrite(ctx, edits); writeErr != nil {
			return false, writeErr
		}
	}
	client.close()
	return len(edits) > 0, nil
}

// runInstallDryRun previews install actions using a disposable temp CODEX_HOME without touching configDir.
func (a *Adapter) runInstallDryRun(
	ctx context.Context,
	configDir, configPath string,
	cfgSnap codexConfigSnapshot,
	hooksPlan plannedHooksFile,
	profilePlan plannedProfileInstall,
	desiredMCP mcpServerConfig,
	out io.Writer,
) error {
	tmpDir, err := os.MkdirTemp("", dryRunTempDirPattern)
	if err != nil {
		return fmt.Errorf("create dry-run temp dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	canonTmpDir := evalSymlinksOrClean(tmpDir)
	canonHooksPath := canonicalHooksPath(configDir)
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)

	client, err := startRPCClient(ctx, a.codexBinary, tmpDir)
	if err != nil {
		return err
	}
	defer client.close()

	var preSubfleetKeys map[string]struct{}
	if hooksPlan.existed && hooksPlan.changed {
		if writeErr := atomicWriteFile(tmpHooksPath, hooksPlan.original); writeErr != nil {
			return writeErr
		}
		preHooks, listErr := client.hooksList(ctx, tmpDir)
		if listErr != nil {
			return listErr
		}
		preSubfleetKeys = collectSubfleetKeys(remapHookEntries(preHooks, tmpDir, canonTmpDir, canonHooksPath))
	}

	if writeErr := atomicWriteFile(tmpHooksPath, hooksPlan.updated); writeErr != nil {
		return writeErr
	}
	postHooks, err := client.hooksList(ctx, tmpDir)
	if err != nil {
		return err
	}
	postSubfleetHooks := filterSubfleetHooks(remapHookEntries(postHooks, tmpDir, canonTmpDir, canonHooksPath))
	if len(postSubfleetHooks) == 0 {
		return errors.New("codex app-server returned no Subfleet user hooks during dry-run")
	}
	client.close()

	configChanged := dryRunConfigWillChange(cfgSnap, desiredMCP, preSubfleetKeys, postSubfleetHooks)
	reportAction(out, configPath, installAction(cfgSnap.existed, configChanged), true)
	reportAction(out, hooksPlan.path, installAction(hooksPlan.existed, hooksPlan.changed), true)
	reportAction(out, profilePlan.path, installAction(profilePlan.existed, profilePlan.changed), true)
	return nil
}

// runUninstall removes Subfleet config, hooks, hook trust entries, and managed profiles from Codex.
func (a *Adapter) runUninstall(ctx context.Context, configDir string, opts setup.Options, out io.Writer) error {
	profilePlan, err := prepareProfileUninstall(configDir, opts)
	if err != nil {
		return err
	}

	configPath := filepath.Join(configDir, configFileName)
	hooksPath := filepath.Join(configDir, hooksConfigFileName)

	if _, statErr := os.Stat(configDir); errors.Is(statErr, os.ErrNotExist) {
		reportUninstallUnchanged(out, configPath, hooksPath, profilePlan.targetPath, opts.DryRun)
		return nil
	} else if statErr != nil {
		return fmt.Errorf("stat %s: %w", configDir, statErr)
	}

	cfgSnap, err := readCodexConfig(configPath)
	if err != nil {
		return err
	}

	hooksOrig, hooksExisted, err := readHooksFile(hooksPath)
	if err != nil {
		return err
	}
	hooksPlan, err := planHooksUninstall(hooksOrig, hooksExisted)
	if err != nil {
		return err
	}
	hooksPlan.path = hooksPath

	if !cfgSnap.hasMCP && !hooksPlan.changed && len(profilePlan.managedPaths) == 0 {
		reportUninstallUnchanged(out, configPath, hooksPath, profilePlan.targetPath, opts.DryRun)
		return nil
	}

	if opts.DryRun {
		return a.runUninstallDryRun(ctx, configDir, configPath, cfgSnap, hooksPlan, profilePlan, out)
	}

	configUpdated, err := a.applyUninstallRPCAndHooks(ctx, configDir, cfgSnap, hooksPlan)
	if err != nil {
		return err
	}

	for _, path := range profilePlan.managedPaths {
		if rmErr := os.Remove(path); rmErr != nil {
			return fmt.Errorf("remove %s: %w", path, rmErr)
		}
	}

	reportAction(out, configPath, uninstallFileAction(configUpdated), false)
	reportAction(out, hooksPath, uninstallFileAction(hooksPlan.changed), false)
	reportProfileUninstall(out, profilePlan, false)
	return nil
}

// runUninstallDryRun verifies app-server reachability in a temp dir and prints planned uninstall actions.
func (a *Adapter) runUninstallDryRun(
	ctx context.Context,
	configDir, configPath string,
	cfgSnap codexConfigSnapshot,
	hooksPlan plannedHooksFile,
	profilePlan plannedProfileUninstall,
	out io.Writer,
) error {
	configChanged, err := a.checkUninstallDryRunConfigChanged(ctx, configDir, cfgSnap, hooksPlan)
	if err != nil {
		return err
	}

	reportAction(out, configPath, uninstallFileAction(configChanged), true)
	reportAction(out, hooksPlan.path, uninstallFileAction(hooksPlan.changed), true)
	reportProfileUninstall(out, profilePlan, true)
	return nil
}

// checkUninstallDryRunConfigChanged verifies app-server reachability in a temp dir when config.toml may change.
func (a *Adapter) checkUninstallDryRunConfigChanged(
	ctx context.Context,
	configDir string,
	cfgSnap codexConfigSnapshot,
	hooksPlan plannedHooksFile,
) (bool, error) {
	needRPC := cfgSnap.hasMCP || (hooksPlan.changed && len(cfgSnap.hooksState) > 0)
	if !needRPC {
		return false, nil
	}
	tmpDir, err := os.MkdirTemp("", dryRunTempDirPattern)
	if err != nil {
		return false, fmt.Errorf("create dry-run temp dir: %w", err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	client, err := startRPCClient(ctx, a.codexBinary, tmpDir)
	if err != nil {
		return false, err
	}
	defer client.close()

	if cfgSnap.hasMCP {
		client.close()
		return true, nil
	}
	stateChanged, err := dryRunUninstallHooksStateChanged(ctx, client, tmpDir, configDir, hooksPlan, cfgSnap)
	if err != nil {
		return false, err
	}
	client.close()
	return stateChanged, nil
}

// applyUninstallRPCAndHooks updates hooks.json and config.toml via app-server, restoring hooks.json on RPC failure.
func (a *Adapter) applyUninstallRPCAndHooks(
	ctx context.Context,
	configDir string,
	cfgSnap codexConfigSnapshot,
	hooksPlan plannedHooksFile,
) (bool, error) {
	needRPC := cfgSnap.hasMCP || (hooksPlan.changed && len(cfgSnap.hooksState) > 0)
	if !needRPC {
		if hooksPlan.changed {
			if err := atomicWriteFile(hooksPlan.path, hooksPlan.updated); err != nil {
				return false, err
			}
		}
		return false, nil
	}

	client, err := startRPCClient(ctx, a.codexBinary, configDir)
	if err != nil {
		return false, err
	}
	defer client.close()

	var beforeHooks []rpcHookEntry
	if hooksPlan.changed {
		beforeHooks, err = client.hooksList(ctx, configDir)
		if err != nil {
			return false, err
		}
	}

	hooksWritten := false
	if hooksPlan.changed {
		if writeErr := atomicWriteFile(hooksPlan.path, hooksPlan.updated); writeErr != nil {
			return false, writeErr
		}
		hooksWritten = true
	}

	edits, err := computeUninstallConfigEdits(ctx, client, configDir, cfgSnap, hooksPlan.changed, beforeHooks)
	if err != nil {
		return false, restoreHooksOnError(hooksPlan, hooksWritten, err)
	}
	if len(edits) > 0 {
		if writeErr := client.configBatchWrite(ctx, edits); writeErr != nil {
			return false, restoreHooksOnError(hooksPlan, hooksWritten, writeErr)
		}
	}
	client.close()
	return len(edits) > 0, nil
}

// computeUninstallConfigEdits builds config/batchWrite edits for MCP removal and hooks.state cleanup/re-keying.
func computeUninstallConfigEdits(
	ctx context.Context,
	client *rpcClient,
	configDir string,
	cfgSnap codexConfigSnapshot,
	hooksChanged bool,
	beforeHooks []rpcHookEntry,
) ([]rpcConfigEdit, error) {
	var edits []rpcConfigEdit
	if cfgSnap.hasMCP {
		edits = append(edits, rpcConfigEdit{
			KeyPath:       mcpServerSubfleetKeyPath,
			MergeStrategy: mergeStrategyReplace,
			Value:         nil,
		})
	}
	if !hooksChanged || len(cfgSnap.hooksState) == 0 {
		return edits, nil
	}
	afterHooks, err := client.hooksList(ctx, configDir)
	if err != nil {
		return nil, err
	}
	stateEdits, err := buildUninstallHooksStateEdits(beforeHooks, afterHooks, cfgSnap.hooksState)
	if err != nil {
		return nil, err
	}
	return append(edits, stateEdits...), nil
}

// restoreHooksOnError restores original hooks.json bytes best-effort if uninstall fails after writing hooks.json.
func restoreHooksOnError(hooksPlan plannedHooksFile, hooksWritten bool, cause error) error {
	if !hooksWritten {
		return cause
	}
	if restoreErr := atomicWriteFile(hooksPlan.path, hooksPlan.original); restoreErr != nil {
		return errors.Join(cause, fmt.Errorf("restore %s after failure: %w", hooksPlan.path, restoreErr))
	}
	return cause
}

// dryRunUninstallHooksStateChanged determines in a disposable temp dir whether hooks.state edits would occur.
func dryRunUninstallHooksStateChanged(
	ctx context.Context,
	client *rpcClient,
	tmpDir, configDir string,
	hooksPlan plannedHooksFile,
	cfgSnap codexConfigSnapshot,
) (bool, error) {
	canonTmpDir := evalSymlinksOrClean(tmpDir)
	canonHooksPath := canonicalHooksPath(configDir)
	tmpHooksPath := filepath.Join(tmpDir, hooksConfigFileName)

	if err := atomicWriteFile(tmpHooksPath, hooksPlan.original); err != nil {
		return false, err
	}
	beforeRaw, err := client.hooksList(ctx, tmpDir)
	if err != nil {
		return false, err
	}
	if writeErr := atomicWriteFile(tmpHooksPath, hooksPlan.updated); writeErr != nil {
		return false, writeErr
	}
	afterRaw, err := client.hooksList(ctx, tmpDir)
	if err != nil {
		return false, err
	}
	before := remapHookEntries(beforeRaw, tmpDir, canonTmpDir, canonHooksPath)
	after := remapHookEntries(afterRaw, tmpDir, canonTmpDir, canonHooksPath)
	edits, err := buildUninstallHooksStateEdits(before, after, cfgSnap.hooksState)
	if err != nil {
		return false, err
	}
	return len(edits) > 0, nil
}

// installAction returns create, update, or unchanged for an install operation.
func installAction(existed, changed bool) string {
	if !changed {
		return actionUnchanged
	}
	if !existed {
		return actionCreate
	}
	return actionUpdate
}

// uninstallFileAction returns update or unchanged for a shared file modified during uninstall.
func uninstallFileAction(changed bool) string {
	if changed {
		return actionUpdate
	}
	return actionUnchanged
}

// reportUninstallUnchanged reports unchanged status for all three Codex setup targets.
func reportUninstallUnchanged(out io.Writer, configPath, hooksPath, profileTarget string, dryRun bool) {
	reportAction(out, configPath, actionUnchanged, dryRun)
	reportAction(out, hooksPath, actionUnchanged, dryRun)
	reportAction(out, profileTarget, actionUnchanged, dryRun)
}

// reportProfileUninstall reports removed managed profiles or unchanged target profile.
func reportProfileUninstall(out io.Writer, plan plannedProfileUninstall, dryRun bool) {
	if len(plan.managedPaths) == 0 {
		reportAction(out, plan.targetPath, actionUnchanged, dryRun)
		return
	}
	for _, path := range plan.managedPaths {
		reportAction(out, path, actionRemove, dryRun)
	}
}

// reportAction writes one human-readable status line to out when provided.
func reportAction(out io.Writer, path, action string, dryRun bool) {
	if out == nil {
		return
	}
	suffix := ""
	if dryRun {
		suffix = dryRunSuffix
	}
	_, _ = fmt.Fprintf(out, "%s: %s%s\n", action, path, suffix)
}
