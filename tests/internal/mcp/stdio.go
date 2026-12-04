//go:build integration

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/tests/internal/harness"
)

// StdioRequest supplies the subprocess identity and the observations selected by the case.
type StdioRequest struct {
	Client            string `json:"client"`
	Caller            string `json:"caller"`
	Depth             string `json:"depth"`
	ObserveProgress   bool   `json:"observe_progress"`
	ObserveDisconnect bool   `json:"observe_disconnect"`
	EmptyListener     bool   `json:"empty_listener"`
}

// ConnectStdio negotiates with the real executable over its stdin and stdout.
func (h *Clients) ConnectStdio(
	ctx context.Context,
	dir, binary, endpoint string,
	in StdioRequest,
	env ...string,
) (any, error) {
	if in.Client == "" || h.clients[in.Client] != nil || (endpoint == "" && !in.EmptyListener) {
		return nil, fmt.Errorf("cannot connect stdio MCP client %q without a fixture listener", in.Client)
	}
	var probe *stdioProbe
	if in.EmptyListener {
		endpoint = ""
	} else if in.ObserveDisconnect {
		var err error
		probe, endpoint, err = startStdioProbe(h.t, endpoint)
		if err != nil {
			return nil, err
		}
	}
	const (
		command         = "mcp"
		urlFlag         = "--url"
		caller          = "SUBFLEET_CALLER="
		depth           = "SUBFLEET_DEPTH="
		config          = "SUBFLEET_CONFIG="
		raceEnv         = "GORACE"
		noRaceExitSleep = " atexit_sleep_ms=0"
	)
	//nolint:noctx // The SDK owns the subprocess lifetime, independently of the handshake context.
	cmd := exec.Command(binary, command, urlFlag, endpoint)
	cmd.Dir = dir
	// A bridge must connect using its URL without trying to load a daemon configuration.
	cmd.Env = append(cmd.Environ(), caller+in.Caller, depth+in.Depth, config+filepath.Join(dir, "unused.yaml"))
	// Keep inherited race options and override only the exit delay for this child.
	cmd.Env = append(cmd.Env, raceEnv+"="+os.Getenv(raceEnv)+noRaceExitSleep)
	cmd.Env = append(cmd.Env, env...)
	commandTransport := &mcp.CommandTransport{Command: cmd, TerminateDuration: harness.Timeout, MaxLineLength: 0}
	var transport mcp.Transport = commandTransport
	if probe != nil {
		commandTransport.TerminateDuration = 3 * harness.Timeout
		probe.command = commandTransport
		transport = probe
	}
	//nolint:exhaustruct_v5 // The SDK defaults the optional client identity metadata.
	client := mcp.NewClient(&mcp.Implementation{Name: "runtime-tests", Version: "1"}, h.progressOptions(ConnectRequest{
		Client: in.Client, ObserveProgress: in.ObserveProgress, Headers: nil, SessionHeaders: nil,
	}))
	limit, cancel := context.WithTimeout(ctx, mcpRequestTimeout)
	defer cancel()
	session, err := client.Connect(limit, transport, nil)
	if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok {
		return map[string]any{"code": json.Number(strconv.FormatInt(rpc.Code, 10)), "message": rpc.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	h.clients[in.Client] = session
	if probe != nil {
		if h.stdioProbe == nil {
			h.stdioProbe = make(map[string]*stdioProbe)
		}
		h.stdioProbe[in.Client] = probe
	}
	result := session.InitializeResult()
	return map[string]any{"protocol": result.ProtocolVersion, "server": result.ServerInfo.Name}, nil
}

// CloseClient disconnects one SDK client without stopping its daemon.
func (h *Clients) CloseClient(_ context.Context, in JoinRequest) (any, error) {
	client := h.clients[in.Client]
	if client == nil {
		return nil, fmt.Errorf("unknown MCP client %q", in.Client)
	}
	delete(h.clients, in.Client)
	return struct{}{}, client.Close()
}

// pendingCall is an asynchronous tool call whose client can cancel it explicitly.
type pendingCall struct {
	done   <-chan callResult
	cancel context.CancelFunc
}

// CancelCall cancels a pending client RPC and observes how it finishes.
func (h *Clients) CancelCall(ctx context.Context, in JoinRequest) (any, error) {
	pending := h.pending[in.Client]
	if pending.done == nil {
		return nil, fmt.Errorf("no pending call on %q", in.Client)
	}
	pending.cancel()
	limit, cancel := context.WithTimeout(ctx, harness.Timeout)
	defer cancel()
	select {
	case result := <-pending.done:
		delete(h.pending, in.Client)
		return map[string]any{"canceled": errors.Is(result.err, context.Canceled)}, nil
	case <-limit.Done():
		return nil, fmt.Errorf("cancel pending MCP call: %w", limit.Err())
	}
}
