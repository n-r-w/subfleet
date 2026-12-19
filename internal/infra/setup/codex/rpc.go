package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	// defaultCodexBinary is the Codex CLI executable name resolved via PATH.
	defaultCodexBinary = "codex"

	// Codex app-server CLI arguments.
	codexAppServerArg = "app-server"
	codexStdioFlag    = "--stdio"

	// JSON-RPC 2.0 protocol constants.
	jsonRPCVersion       = "2.0"
	rpcClientName        = "subfleet"
	rpcClientVersion     = "setup"
	rpcMethodInitialize  = "initialize"
	rpcMethodInitialized = "initialized"
	rpcMethodHooksList   = "hooks/list"
	rpcMethodBatchWrite  = "config/batchWrite"

	// Codex config/batchWrite and hooks/list protocol values.
	mergeStrategyReplace   = "replace"
	hookSourceUser         = "user"
	hookTrustStatusTrusted = "trusted"
	hooksStateKeyPrefix    = "hooks.state."

	// RPC framing and shutdown bounds.
	maxRPCFrameBytes   = 4 * 1024 * 1024
	rpcShutdownTimeout = 2 * time.Second
)

// AppServer spawns short-lived `codex app-server --stdio` sessions for Codex setup.
type AppServer struct {
	// codexBinary is the executable name or path invoked for `app-server --stdio`.
	codexBinary string
}

var _ codexuc.AppServer = (*AppServer)(nil)

// NewAppServer constructs an AppServer factory targeting the `codex` binary from PATH.
func NewAppServer() *AppServer {
	return newAppServerWithBinary(defaultCodexBinary)
}

// newAppServerWithBinary constructs an AppServer factory targeting an explicit codex binary path.
func newAppServerWithBinary(codexBinary string) *AppServer {
	return &AppServer{codexBinary: codexBinary}
}

// Start launches `codex app-server --stdio` isolated to codexHome and completes the initialize handshake.
func (a *AppServer) Start(ctx context.Context, codexHome string) (codexuc.RPCSession, error) {
	return startRPCClient(ctx, a.codexBinary, codexHome)
}

// lockedBuffer is a concurrency-safe byte buffer for capturing subprocess stderr under -race.
type lockedBuffer struct {
	// mu guards concurrent writes and reads of buf.
	mu sync.Mutex
	// buf accumulates stderr bytes emitted by the subprocess.
	buf bytes.Buffer
}

var _ io.Writer = (*lockedBuffer)(nil)

// Write appends p to the buffer safely across goroutines.
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns the trimmed stderr text captured so far.
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// rpcClient communicates with a short-lived `codex app-server --stdio` subprocess via NDJSON.
type rpcClient struct {
	// cmd is the running `codex app-server --stdio` subprocess.
	cmd *exec.Cmd
	// stdin carries outbound JSON-RPC frames to the subprocess.
	stdin io.WriteCloser
	// stdout reads inbound NDJSON frames from the subprocess.
	stdout *bufio.Reader
	// stderr captures subprocess diagnostics for error reporting.
	stderr *lockedBuffer
	// waitDone receives the subprocess exit error from cmd.Wait.
	waitDone chan error
	// nextID allocates monotonically increasing JSON-RPC request IDs.
	nextID int64
	// closed tracks whether Close has already terminated the subprocess.
	closed bool
}

var _ codexuc.RPCSession = (*rpcClient)(nil)

// rpcRequest is an outbound JSON-RPC 2.0 request frame.
type rpcRequest struct {
	// JSONRPC is the protocol version string ("2.0").
	JSONRPC string `json:"jsonrpc"`
	// ID correlates the server response with this request.
	ID int64 `json:"id"`
	// Method names the remote procedure to invoke.
	Method string `json:"method"`
	// Params holds the method-specific request payload.
	Params any `json:"params"`
}

// rpcNotification is an outbound JSON-RPC 2.0 notification frame.
type rpcNotification struct {
	// JSONRPC is the protocol version string ("2.0").
	JSONRPC string `json:"jsonrpc"`
	// Method names the notification event.
	Method string `json:"method"`
	// Params holds the notification payload.
	Params any `json:"params"`
}

// rpcIncomingFrame decodes a server NDJSON frame without requiring a "jsonrpc" field.
type rpcIncomingFrame struct {
	// ID identifies the request a response corresponds to; empty for notifications.
	ID jsontext.Value `json:"id"`
	// Method is non-empty for unsolicited notifications or server-initiated requests.
	Method string `json:"method"`
	// Result carries the raw JSON result payload on success.
	Result jsontext.Value `json:"result"`
	// Error carries the JSON-RPC error object on failure.
	Error *rpcError `json:"error"`
}

// rpcError represents a JSON-RPC error object returned by codex app-server.
type rpcError struct {
	// Code is the numeric JSON-RPC error code.
	Code int `json:"code"`
	// Message is the human-readable error description.
	Message string `json:"message"`
}

// rpcInitializeParams holds parameters for the initialize handshake request.
type rpcInitializeParams struct {
	// ClientInfo identifies this setup client to the server.
	ClientInfo rpcClientInfo `json:"clientInfo"`
	// Capabilities advertises optional client protocol capabilities.
	Capabilities map[string]any `json:"capabilities"`
}

// rpcClientInfo identifies the Subfleet setup client to codex app-server.
type rpcClientInfo struct {
	// Name is the client identifier reported during initialization.
	Name string `json:"name"`
	// Version is the client version label reported during initialization.
	Version string `json:"version"`
}

// rpcHooksListParams holds parameters for hooks/list.
type rpcHooksListParams struct {
	// CWDs lists working directories whose hooks should be inspected.
	CWDs []string `json:"cwds"`
}

// rpcHooksListResponse decodes the result payload of hooks/list.
type rpcHooksListResponse struct {
	// Data holds per-cwd hook listings returned by the server.
	Data []rpcHooksListBucket `json:"data"`
}

// rpcHooksListBucket holds one cwd's hooks returned by hooks/list.
type rpcHooksListBucket struct {
	// CWD is the working directory associated with Hooks.
	CWD string `json:"cwd"`
	// Hooks lists all hook entries discovered for CWD.
	Hooks []rpcHookEntry `json:"hooks"`
}

// rpcHookEntry represents a single hook entry returned by codex app-server hooks/list.
type rpcHookEntry struct {
	// Key uniquely identifies the hook entry within config.toml [hooks.state].
	Key string `json:"key"`
	// EventName is the Codex hook lifecycle event name.
	EventName string `json:"eventName"`
	// HandlerType identifies the hook execution kind (for example, "command").
	HandlerType string `json:"handlerType"`
	// Command is the shell command string configured for the hook.
	Command string `json:"command"`
	// SourcePath is the hooks.json file path that defines the hook.
	SourcePath string `json:"sourcePath"`
	// Source indicates hook scope (for example, "user" or "project").
	Source string `json:"source"`
	// Enabled reports whether the hook is currently active.
	Enabled bool `json:"enabled"`
	// CurrentHash is the server-computed hash of the current hook definition.
	CurrentHash string `json:"currentHash"`
	// TrustStatus reports whether the hook hash is currently trusted.
	TrustStatus string `json:"trustStatus"`
}

// rpcBatchWriteParams holds parameters for config/batchWrite.
type rpcBatchWriteParams struct {
	// Edits lists the atomic config.toml mutations to apply together.
	Edits []rpcConfigEdit `json:"edits"`
}

// rpcConfigEdit describes one atomic key replacement or deletion in config.toml.
type rpcConfigEdit struct {
	// KeyPath is the dotted TOML key path to modify.
	KeyPath string `json:"keyPath"`
	// MergeStrategy selects how Value is applied (always "replace").
	MergeStrategy string `json:"mergeStrategy"`
	// Value is the JSON-encoded value to set, or nil to delete KeyPath.
	Value any `json:"value"`
}

// startRPCClient launches `codex app-server --stdio` isolated to codexHome and completes the handshake.
func startRPCClient(ctx context.Context, binary, codexHome string) (*rpcClient, error) {
	cmd := exec.CommandContext(ctx, binary, codexAppServerArg, codexStdioFlag)
	cmd.Dir = codexHome
	cmd.Env = withEnvVar(os.Environ(), HomeEnvVar, codexHome)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open codex app-server stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("open codex app-server stdout pipe: %w", err)
	}
	stderrBuf := &lockedBuffer{
		mu:  sync.Mutex{},
		buf: bytes.Buffer{},
	}
	cmd.Stderr = stderrBuf

	if startErr := cmd.Start(); startErr != nil {
		return nil, fmt.Errorf("start %s %s %s: %w", binary, codexAppServerArg, codexStdioFlag, startErr)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	client := &rpcClient{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   bufio.NewReaderSize(stdoutPipe, maxRPCFrameBytes),
		stderr:   stderrBuf,
		waitDone: waitDone,
		nextID:   0,
		closed:   false,
	}
	if initErr := client.initialize(ctx); initErr != nil {
		client.Close()
		return nil, initErr
	}
	return client, nil
}

// initialize performs the initialize request and initialized notification handshake.
func (c *rpcClient) initialize(ctx context.Context) error {
	params := rpcInitializeParams{
		ClientInfo: rpcClientInfo{
			Name:    rpcClientName,
			Version: rpcClientVersion,
		},
		Capabilities: map[string]any{},
	}
	if _, err := c.call(ctx, rpcMethodInitialize, params); err != nil {
		return fmt.Errorf("codex app-server initialize: %w", err)
	}
	notif := rpcNotification{
		JSONRPC: jsonRPCVersion,
		Method:  rpcMethodInitialized,
		Params:  map[string]any{},
	}
	if err := c.sendFrame(notif); err != nil {
		return fmt.Errorf("codex app-server initialized notification: %w", err)
	}
	return nil
}

// HooksList fetches global user hooks (source == "user") for codexHome.
func (c *rpcClient) HooksList(ctx context.Context, codexHome string) ([]codexuc.HookEntry, error) {
	raw, err := c.call(ctx, rpcMethodHooksList, rpcHooksListParams{CWDs: []string{codexHome}})
	if err != nil {
		return nil, fmt.Errorf("codex app-server %s: %w", rpcMethodHooksList, err)
	}
	var resp rpcHooksListResponse
	if unmarshalErr := json.Unmarshal(raw, &resp); unmarshalErr != nil {
		return nil, fmt.Errorf("decode %s response: %w", rpcMethodHooksList, unmarshalErr)
	}
	var userHooks []codexuc.HookEntry
	for _, bucket := range resp.Data {
		for i := range bucket.Hooks {
			h := &bucket.Hooks[i]
			if h.Source != hookSourceUser {
				continue
			}
			userHooks = append(userHooks, codexuc.HookEntry{
				Key:         h.Key,
				EventName:   h.EventName,
				HandlerType: h.HandlerType,
				Command:     h.Command,
				SourcePath:  h.SourcePath,
				Enabled:     h.Enabled,
				CurrentHash: h.CurrentHash,
				Trusted:     h.TrustStatus == hookTrustStatusTrusted,
			})
		}
	}
	return userHooks, nil
}

// ConfigBatchWrite applies a batch of atomic config.toml edits via codex app-server.
func (c *rpcClient) ConfigBatchWrite(ctx context.Context, edits []codexuc.ConfigEdit) error {
	wireEdits := make([]rpcConfigEdit, 0, len(edits))
	for i := range edits {
		wireEdit, err := toRPCConfigEdit(&edits[i])
		if err != nil {
			return err
		}
		wireEdits = append(wireEdits, wireEdit)
	}
	if _, err := c.call(ctx, rpcMethodBatchWrite, rpcBatchWriteParams{Edits: wireEdits}); err != nil {
		return fmt.Errorf("codex app-server %s: %w", rpcMethodBatchWrite, err)
	}
	return nil
}

// toRPCConfigEdit converts one untagged usecase ConfigEdit into a codex app-server wire edit.
func toRPCConfigEdit(edit *codexuc.ConfigEdit) (rpcConfigEdit, error) {
	switch edit.Kind {
	case codexuc.ConfigEditSetMCP:
		mcp, ok := edit.MCP.Get()
		if !ok {
			return rpcConfigEdit{}, errors.New("missing MCP server spec for set_mcp edit")
		}
		return rpcConfigEdit{
			KeyPath:       mcpServerSubfleetKeyPath,
			MergeStrategy: mergeStrategyReplace,
			Value: mcpServerConfig{
				Command:        mcp.Command,
				Args:           mcp.Args,
				EnvVars:        mcp.EnvVars,
				ToolTimeoutSec: mcp.ToolTimeoutSec,
			},
		}, nil
	case codexuc.ConfigEditDeleteMCP:
		return rpcConfigEdit{
			KeyPath:       mcpServerSubfleetKeyPath,
			MergeStrategy: mergeStrategyReplace,
			Value:         nil,
		}, nil
	case codexuc.ConfigEditSetHookTrust:
		return rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(edit.HookKey),
			MergeStrategy: mergeStrategyReplace,
			Value: hookStateWriteValue{
				Enabled:     true,
				TrustedHash: edit.TrustedHash,
			},
		}, nil
	case codexuc.ConfigEditSetHookState:
		return rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(edit.HookKey),
			MergeStrategy: mergeStrategyReplace,
			Value:         hookStateWriteMap(edit.HookState),
		}, nil
	case codexuc.ConfigEditDeleteHookState:
		return rpcConfigEdit{
			KeyPath:       hooksStateKeyPath(edit.HookKey),
			MergeStrategy: mergeStrategyReplace,
			Value:         nil,
		}, nil
	default:
		return rpcConfigEdit{}, fmt.Errorf("unsupported codex config edit kind %q", edit.Kind)
	}
}

// call sends one JSON-RPC request and waits for the matching response ID, skipping notifications.
func (c *rpcClient) call(ctx context.Context, method string, params any) (jsontext.Value, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.nextID++
	reqID := c.nextID
	req := rpcRequest{
		JSONRPC: jsonRPCVersion,
		ID:      reqID,
		Method:  method,
		Params:  params,
	}
	if err := c.sendFrame(req); err != nil {
		return nil, err
	}
	return c.readResponse(ctx, reqID)
}

// sendFrame marshals one NDJSON line and writes it to the subprocess stdin.
func (c *rpcClient) sendFrame(frame any) error {
	encoded, err := json.Marshal(frame)
	if err != nil {
		return fmt.Errorf("marshal rpc frame: %w", err)
	}
	encoded = append(encoded, '\n')
	if _, writeErr := c.stdin.Write(encoded); writeErr != nil {
		c.Close()
		return c.withStderr(fmt.Errorf("write rpc frame: %w", writeErr))
	}
	return nil
}

// readResponse reads NDJSON lines until a response matching expectedID arrives.
func (c *rpcClient) readResponse(ctx context.Context, expectedID int64) (jsontext.Value, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line, readErr := c.stdout.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			result, matched, frameErr := parseIncomingResponse(trimmed, expectedID)
			if frameErr != nil {
				return nil, c.withStderr(frameErr)
			}
			if matched {
				return result, nil
			}
		}
		if readErr != nil {
			c.Close()
			if errors.Is(readErr, io.EOF) {
				return nil, c.withStderr(errors.New("codex app-server closed stdout before responding"))
			}
			return nil, c.withStderr(fmt.Errorf("read codex app-server stdout: %w", readErr))
		}
	}
}

// parseIncomingResponse checks whether one NDJSON frame is the response for expectedID.
func parseIncomingResponse(line []byte, expectedID int64) (jsontext.Value, bool, error) {
	var frame rpcIncomingFrame
	if err := json.Unmarshal(line, &frame); err != nil {
		return nil, false, fmt.Errorf("parse codex app-server JSON frame: %w", err)
	}
	// Skip unsolicited notifications and server-initiated requests.
	rawID := bytes.TrimSpace(frame.ID)
	if frame.Method != "" || len(rawID) == 0 {
		return nil, false, nil
	}
	if string(rawID) != strconv.FormatInt(expectedID, 10) {
		return nil, false, nil
	}
	if frame.Error != nil {
		return nil, true, fmt.Errorf("rpc error %d: %s", frame.Error.Code, frame.Error.Message)
	}
	return frame.Result, true, nil
}

// Close terminates the codex app-server subprocess cleanly.
func (c *rpcClient) Close() {
	if c.closed {
		return
	}
	c.closed = true
	_ = c.stdin.Close()

	timer := time.NewTimer(rpcShutdownTimeout)
	defer timer.Stop()
	select {
	case <-c.waitDone:
	case <-timer.C:
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-c.waitDone
	}
}

// withStderr appends captured subprocess stderr text to err when non-empty.
func (c *rpcClient) withStderr(err error) error {
	if msg := c.stderr.String(); msg != "" {
		return fmt.Errorf("%w (stderr: %s)", err, msg)
	}
	return err
}

// hooksStateKeyPath formats a Codex hooks.state dotted keyPath with TOML basic-string quoting.
func hooksStateKeyPath(key string) string {
	return hooksStateKeyPrefix + strconv.Quote(key)
}

// withEnvVar returns a copy of baseEnv with key set to value, replacing any prior entry for key.
func withEnvVar(baseEnv []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(baseEnv)+1)
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, prefix+value)
}
