package session

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
)

// checkConfig reads the merged config before opening a thread because CLI table overrides
// can retain nested tool policies and static environment variables.
func (t *Transport) checkConfig(ctx context.Context, cwd string, want launch.Registration) error {
	const method = "config/read"
	raw, err := t.Call(ctx, method, map[string]string{cwdKey: cwd}, ignoreNotification)
	if err != nil {
		return err
	}
	var reply struct {
		Config struct {
			Servers map[string]jsontext.Value `json:"mcp_servers"`
		} `json:"config"`
	}
	if err = json.Unmarshal(raw, &reply); err != nil {
		return fmt.Errorf("decode effective Codex configuration: %w", err)
	}
	if conflict := checkOtherBridges(reply.Config.Servers, want); conflict != nil {
		return conflict
	}
	return t.checkRegistration(reply.Config.Servers[launch.ServerName], want)
}

// checkOtherBridges rejects enabled MCP servers that launch the same Subfleet bridge under another name.
func checkOtherBridges(servers map[string]jsontext.Value, want launch.Registration) error {
	for name, value := range servers {
		if name == launch.ServerName {
			continue
		}
		var other struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Enabled *bool    `json:"enabled"`
		}
		if err := json.Unmarshal(value, &other); err != nil {
			return err
		}
		if (other.Enabled == nil || *other.Enabled) &&
			(other.Command == want.Command || filepath.Base(other.Command) == launch.ServerName) &&
			slices.Contains(other.Args, want.Args[0]) {
			return fmt.Errorf("conflicting Subfleet bridge in Codex mcp_servers.%s", name)
		}
	}
	return nil
}

// toolPolicy holds the effective per-tool approval override read from Codex configuration.
type toolPolicy struct {
	// Approval is the configured approval_mode for a specific MCP tool.
	Approval string `json:"approval_mode"`
}

// checkRegistration verifies the effective Subfleet MCP entry and stores non-approve tool overrides.
func (t *Transport) checkRegistration(raw jsontext.Value, want launch.Registration) error {
	var got struct {
		launch.Registration
		URL   string                `json:"url"`
		Env   map[string]string     `json:"env"`
		Omit  []string              `json:"omit_tools_from"`
		Tools map[string]toolPolicy `json:"tools"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return fmt.Errorf("read effective Codex %s: %w", launch.ServerKey, err)
	}
	if !got.Matches(want) || got.URL != "" || len(got.Omit) != 0 {
		return errors.New("managed Codex did not enable the required local Subfleet bridge and tools")
	}
	for _, key := range want.EnvVars {
		if _, ok := got.Env[key]; ok {
			return fmt.Errorf("managed Codex Subfleet server overrides %s", key)
		}
	}
	if _, ok := got.Env[env.SessionIDEnv]; ok {
		return errors.New("managed Codex Subfleet server has a conflicting delegated binding")
	}
	if got.Approval != launch.Approve {
		return errors.New("managed Codex did not enable non-interactive Subfleet tool approval")
	}
	// An override only matters when this owner can use the tool.
	for name, tool := range got.Tools {
		if tool.Approval == "" || tool.Approval == launch.Approve {
			delete(got.Tools, name)
		}
	}
	t.toolPolicies = got.Tools
	return nil
}

// ignoreNotification discards notifications during synchronous RPC calls that do not emit progress.
func ignoreNotification(framing.Envelope) error { return nil }

// checkThread verifies that the acquired managed thread is idle, persistent, and matches policy.
func checkThread(raw jsontext.Value, cwd, model, effort string) error {
	var reply struct {
		Thread struct {
			CWD       string `json:"cwd"`
			Ephemeral bool   `json:"ephemeral"`
			Status    struct {
				Type string `json:"type"`
			} `json:"status"`
			Turns []jsontext.Value `json:"turns"`
		} `json:"thread"`
		CWD      string `json:"cwd"`
		Approval string `json:"approvalPolicy"`
		Sandbox  struct {
			Type string `json:"type"`
		} `json:"sandbox"`
		Model  string `json:"model"`
		Effort string `json:"reasoningEffort"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return fmt.Errorf("decode managed Codex thread: %w", err)
	}
	if reply.CWD != cwd || reply.Thread.CWD != cwd {
		return fmt.Errorf(
			"managed Codex thread workspace %q (effective %q) does not match %q",
			reply.Thread.CWD,
			reply.CWD,
			cwd,
		)
	}
	// turn/start can steer an existing native turn. Never open a busy thread for Send.
	const idle = "idle"
	if reply.Thread.Status.Type != idle {
		return fmt.Errorf("expected an idle Codex thread, got %q", reply.Thread.Status.Type)
	}
	if reply.Thread.Ephemeral || len(reply.Thread.Turns) != 0 {
		return errors.New("expected a persistent Codex thread without replayed turns")
	}
	if reply.Approval != DenyApproval {
		return fmt.Errorf("managed Codex thread requires interactive approval: %q", reply.Approval)
	}
	const workspace = "workspaceWrite"
	if reply.Sandbox.Type != workspace {
		return fmt.Errorf("unexpected managed Codex sandbox %q", reply.Sandbox.Type)
	}
	if model != "" && reply.Model != model {
		return fmt.Errorf("managed Codex selected model %q instead of %q", reply.Model, model)
	}
	if effort != "" && reply.Effort != effort {
		return fmt.Errorf("managed Codex selected reasoning effort %q instead of %q", reply.Effort, effort)
	}
	return nil
}

// checkTools verifies that the live thread exposes the exact bound Subfleet tool inventory.
func (t *Transport) checkTools(ctx context.Context, id string, bridge launch.Bridge) error {
	tools, err := t.threadTools(ctx, id)
	if err != nil {
		return err
	}
	names, err := bridge.ListedTools(ctx)
	if err != nil {
		return fmt.Errorf("wait for bound Subfleet tool listing: %w", err)
	}
	for _, name := range names {
		if _, ok := tools[name]; !ok {
			return fmt.Errorf("managed Codex did not expose bound Subfleet tool %q", name)
		}
	}
	if len(names) == 0 || len(names) != len(tools) {
		return errors.New("managed Codex thread and bound Subfleet tool inventory differ")
	}
	return t.checkApprovals(tools)
}

// RecheckToolApprovals checks exceptions against current grants before a turn.
// The SDK listing used for readiness only describes the first inventory.
func (t *Transport) RecheckToolApprovals(ctx context.Context) error {
	if len(t.toolPolicies) == 0 {
		return nil
	}
	tools, err := t.threadTools(ctx, t.controls.thread)
	if err != nil {
		return err
	}
	return t.checkApprovals(tools)
}

// checkApprovals rejects any exposed tool with a conflicting non-approve policy override.
func (t *Transport) checkApprovals(tools map[string]jsontext.Value) error {
	for name, policy := range t.toolPolicies {
		if _, ok := tools[name]; ok {
			return fmt.Errorf("conflicting Codex approval mode %q for Subfleet tool %s", policy.Approval, name)
		}
	}
	return nil
}

// threadTools queries the thread's live MCP connection rather than a separate discovery client.
func (t *Transport) threadTools(ctx context.Context, id string) (map[string]jsontext.Value, error) {
	const method, connected, detail = "mcpServerStatus/list", "connected", "toolsAndAuthOnly"
	params := map[string]string{framing.NativeThreadKey: id, "serverName": launch.ServerName, "detail": detail}
	raw, err := t.Call(ctx, method, params, ignoreNotification)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Data []struct {
			Name   string `json:"name"`
			Status string `json:"runtimeStatus"`
			HTTP   string `json:"httpOrigin"`
			Info   struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
			Tools map[string]jsontext.Value `json:"tools"`
			Error string                    `json:"toolsError"`
		} `json:"data"`
	}
	if err = json.Unmarshal(raw, &reply); err != nil {
		return nil, fmt.Errorf("decode Codex server status: %w", err)
	}
	if len(reply.Data) != 1 {
		return nil, fmt.Errorf("expected one Codex Subfleet server, found %d", len(reply.Data))
	}
	status := reply.Data[0]
	if status.Error != "" {
		return nil, fmt.Errorf("managed Codex Subfleet tool discovery: %s", status.Error)
	}
	if status.Name != launch.ServerName || status.Status != connected || status.HTTP != "" ||
		status.Info.Name != launch.ServerName {
		return nil, fmt.Errorf(
			"managed Codex Subfleet stdio server is not connected (server %q, status %q)",
			status.Info.Name,
			status.Status,
		)
	}
	return status.Tools, nil
}
