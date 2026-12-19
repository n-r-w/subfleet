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

// Read the merged config before opening a thread. In particular, CLI overrides
// of a table can retain nested tool policies and static environment variables.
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
	return checkRegistration(reply.Config.Servers[launch.ServerName], want)
}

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

func checkRegistration(raw jsontext.Value, want launch.Registration) error {
	var got struct {
		launch.Registration
		URL   string            `json:"url"`
		Env   map[string]string `json:"env"`
		Omit  []string          `json:"omit_tools_from"`
		Tools map[string]struct {
			Approval string `json:"approval_mode"`
		} `json:"tools"`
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
	for name, tool := range got.Tools {
		if tool.Approval != "" && tool.Approval != launch.Approve {
			return fmt.Errorf("conflicting Codex approval mode %q for Subfleet tool %s", tool.Approval, name)
		}
	}
	return nil
}

func ignoreNotification(framing.Envelope) error { return nil }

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

// A named, thread-scoped query reuses the thread's live MCP connection, not
// a separately initialized discovery client or an offline catalog.
func (t *Transport) checkTools(ctx context.Context, id string, bridge launch.Bridge) error {
	const method, connected, detail = "mcpServerStatus/list", "connected", "toolsAndAuthOnly"
	params := map[string]string{framing.NativeThreadKey: id, "serverName": launch.ServerName, "detail": detail}
	raw, err := t.Call(ctx, method, params, ignoreNotification)
	if err != nil {
		return err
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
		return fmt.Errorf("decode Codex server status: %w", err)
	}
	if len(reply.Data) != 1 {
		return fmt.Errorf("expected one Codex Subfleet server, found %d", len(reply.Data))
	}
	status := reply.Data[0]
	if status.Error != "" {
		return fmt.Errorf("managed Codex Subfleet tool discovery: %s", status.Error)
	}
	if status.Name != launch.ServerName || status.Status != connected || status.HTTP != "" ||
		status.Info.Name != launch.ServerName {
		return fmt.Errorf(
			"managed Codex Subfleet stdio server is not connected (server %q, status %q)",
			status.Info.Name,
			status.Status,
		)
	}
	names, err := bridge.ListedTools(ctx)
	if err != nil {
		return fmt.Errorf("wait for bound Subfleet tool listing: %w", err)
	}
	for _, name := range names {
		if _, ok := status.Tools[name]; !ok {
			return fmt.Errorf("managed Codex did not expose bound Subfleet tool %q", name)
		}
	}
	if len(names) == 0 || len(names) != len(status.Tools) {
		return errors.New("managed Codex thread and bound Subfleet tool inventory differ")
	}
	return nil
}
