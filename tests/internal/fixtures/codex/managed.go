//go:build integration

package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"

	configenv "github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	mcptest "github.com/n-r-w/subfleet/tests/internal/mcp"
)

// managedPIDFile records the managed app-server process in the private fixture directory.
const managedPIDFile = "managed-codex.pid"

// managedProofFile lets the public MCP probe reuse the case-local native bridge binding.
const managedProofFile = "managed-codex.proof"

// InstallManaged configures an isolated app-server and real bound MCP client.
func (h *Fixture) InstallManaged(client string, withWorker, gateCatalog bool) (any, error) {
	if gateCatalog {
		if err := h.openCatalogGate(); err != nil {
			return nil, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	const wrapper = `#!/bin/sh
if [ "$1" = --version ]; then echo 'codex-cli 0.179.0'; exit; fi
case " $* " in
  *"mcp_servers.subfleet="*)
    printf '%%s\n' "$$" > %q
    if [ %t = true ]; then (umask 077; printf '%%s' "$%s" > %q); fi
    ;;
esac
GORACE=atexit_sleep_ms=0 CODEX_FIXTURE_PEER=1 exec %q -test.run='^TestCodexFixturePeer$' -- "$@"
`
	script := fmt.Appendf(nil, wrapper, filepath.Join(h.dir, managedPIDFile),
		withWorker, configenv.ManagedProofEnv, filepath.Join(h.dir, managedProofFile), exe)
	if err = testfs.WriteExecutable(filepath.Join(h.dir, "managed-codex"), script); err != nil {
		return nil, err
	}
	const config = `server: {port: 0, state_dir: state, auto_archive_after_days: 0}
backends:
  root: {type: codex, bin: ./managed-codex, codex_home: %q, env: {MANAGED_CLIENT: %q}}
%sorchestrator:
  managed: {coding: {backend: root, model: fixture, thinking: high, instructions: Shared}}
%s`
	const workerBackend = "  pi: {type: pi, bin: ./pi-fixture, session_dir: native}\n"
	const workerRole = "  agents: [worker]\nagents: {worker: {backend: pi, description: Test worker}}\n"
	var backend, role string
	if withWorker {
		backend, role = workerBackend, workerRole
	}
	err = harness.WriteConfig(h.dir, fmt.Sprintf(config, h.dir, client, backend, role))
	return map[string]string{"cwd": h.dir}, err
}

// ManagedBridgeEnv configures a test bridge for the native launch's verified binding.
func (h *Fixture) ManagedBridgeEnv() (string, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, managedProofFile))
	if err != nil {
		return "", err
	}
	return configenv.ManagedProofEnv + "=" + string(raw), nil
}

// ObserveManagedProcess checks whether the last managed app-server process has exited.
func (h *Fixture) ObserveManagedProcess(_ context.Context, _ struct{}) (any, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, managedPIDFile))
	if err != nil {
		return nil, err
	}
	gone, err := harness.ProcessesGone(string(raw))
	return map[string]bool{"gone": gone}, err
}

// managedWireFile records requests received by the opted-in lifecycle peer.
const managedWireFile = "managed-codex-wire.jsonl"

// ObserveManagedWire returns the ordered native requests recorded by the lifecycle peer.
func (h *Fixture) ObserveManagedWire(_ context.Context, _ struct{}) (any, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, managedWireFile))
	if err != nil {
		return nil, err
	}
	var events []jsontext.Value
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if line != "" {
			events = append(events, jsontext.Value(line))
		}
	}
	return map[string]any{"requests": events}, nil
}

// recordManagedWire appends one complete request observation before acknowledging it.
func recordManagedWire(t *testing.T, home string, observation any) {
	t.Helper()
	raw, err := json.Marshal(observation)
	require.NoError(t, err)
	f, err := os.OpenFile(filepath.Join(home, managedWireFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.Write(append(raw, '\n'))
	require.NoError(t, errors.Join(err, f.Close()))
}

// managedInput records the wire text and ordered digests of the decoded data URLs.
func managedInput(t *testing.T, method string, p map[string]any) map[string]any {
	t.Helper()
	const imageKind, textKind = "image", "text"
	images := []harness.ImageDigest{}
	var texts []string
	for _, raw := range p["input"].([]any) {
		part := raw.(map[string]any)
		switch part["type"] {
		case textKind:
			texts = append(texts, part["text"].(string))
		case imageKind:
			const prefix, separator = "data:", ";base64,"
			dataURL, hasPrefix := strings.CutPrefix(part["url"].(string), prefix)
			mediaType, encoded, hasSeparator := strings.Cut(dataURL, separator)
			require.True(t, hasPrefix && hasSeparator, "image input did not contain a base64 data URL")
			data, err := base64.StdEncoding.DecodeString(encoded)
			require.NoError(t, err)
			images = append(images, harness.DigestImage(mediaType, data))
		}
	}
	return map[string]any{"method": method, "text": strings.Join(texts, "\n"), "images": images}
}

// RunManagedPeer replays a managed item lifecycle selected by the submitted prompt.
func RunManagedPeer(t *testing.T) {
	t.Helper()
	// Arrange the effective CLI registration and connect to the private daemon.
	var config map[string]any
	for _, arg := range os.Args {
		if strings.HasPrefix(arg, "mcp_servers.subfleet=") {
			require.NoError(t, toml.Unmarshal([]byte(arg), &config))
		}
	}
	if config == nil {
		runManagedQuotaProbePeer(t)
		return
	}
	entry := config["mcp_servers"].(map[string]any)["subfleet"].(map[string]any)
	var args []string
	for _, arg := range entry["args"].([]any) {
		args = append(args, arg.(string))
	}
	cmd := exec.CommandContext(t.Context(), os.Getenv("MANAGED_CLIENT"), args...)
	//nolint:exhaustruct_v5 // The SDK defaults optional client metadata.
	sdk := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	var client *mcp.ClientSession
	scanner := bufio.NewScanner(os.Stdin)
	const fixtureFrameBuffer = 18 << 20 // The lifecycle case sends an image data URI larger than 16 MiB.
	scanner.Buffer(nil, fixtureFrameBuffer)
	thread := managedNativeThread
	home := os.Getenv("CODEX_HOME")
	_, traceErr := os.Stat(filepath.Join(home, managedLifecycleFile))
	gatedCatalog := compactionFileExists(t, home, catalogFIFO)
	trace := traceErr == nil || gatedCatalog
	if gatedCatalog {
		recordManagedWire(t, home, map[string]string{"method": "process/start"})
	}
	compactGate := openCompactionGate(t, home)
	settleMemoryTurns := compactionFileExists(t, home, managedMemoryRepliesFile)
	require.True(t, trace || errors.Is(traceErr, os.ErrNotExist), "inspect lifecycle marker: %v", traceErr)
	var turn, prompt, answer string
	var steerGate *os.File
	turns := 0
	discoveredOnce := false
	// Act on each ordered request using the actual bound tool inventory.
	for scanner.Scan() {
		var req struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		reply := func(result any) { codexFrame(t, map[string]any{"id": req.ID, "result": result}) }
		p := req.Params
		switch req.Method {
		case "initialize":
			reply(struct{}{})
		case "initialized":
		case "config/read":
			reply(map[string]any{"config": config})
		case framing.ThreadStart, framing.ThreadResume:
			if trace {
				requested, _ := p[framing.NativeThreadKey].(string)
				recordManagedWire(t, home, map[string]string{"method": req.Method, "thread_id": requested})
			}
			replyModel, replyEffort := managedFixtureModel, "high"
			if req.Method == framing.ThreadResume {
				thread = p[framing.NativeThreadKey].(string)
				if rejectManagedResume(t, thread) {
					managedRequestError(t, req.ID, managedMissingThread)
					continue
				}
			} else {
				if checkManagedReplacement(t) {
					thread = managedFreshThread
				}
				// Dynamic live-catalog cases validate requested launch models so stale overrides trigger fallback.
				var rejectReason string
				replyModel, replyEffort, rejectReason = resolveManagedStartSelection(t, home, p)
				if rejectReason != "" {
					managedRequestError(t, req.ID, rejectReason)
					continue
				}
			}
			if client == nil {
				if settleMemoryTurns {
					// These cases test the daemon's HTTP MCP contract, not the stdio bridge process.
					require.Len(t, args, 3)
					client = mcptest.ConnectHTTP(t, args[2], mcptest.HTTPBinding{
						Proof:     os.Getenv(configenv.ManagedProofEnv),
						Delegated: "",
					})
				} else {
					var err error
					client, err = sdk.Connect(
						t.Context(),
						&mcp.CommandTransport{Command: cmd, TerminateDuration: 0, MaxLineLength: 0},
						nil,
					)
					require.NoError(t, err)
					t.Cleanup(func() { _ = client.Close() })
				}
			}
			reply(map[string]any{
				"thread": map[string]any{
					"id":     thread,
					"cwd":    p["cwd"],
					"status": map[string]string{"type": "idle"},
				},
				"approvalPolicy":  "never",
				"cwd":             p["cwd"],
				"sandbox":         map[string]string{"type": "dangerFullAccess"},
				"model":           replyModel,
				"modelProvider":   "fixture-provider",
				"reasoningEffort": replyEffort,
			})
		case "model/list":
			if liveSpec, hasLive := loadManagedCatalogSpec(t, home, managedLiveCatalogFile); hasLive {
				if gatedCatalog && !discoveredOnce {
					signal, gated := awaitCatalogGate(t, home)
					if gated && signal == catalogFail {
						return
					}
					recordManagedWire(t, home, map[string]string{"method": "catalog/released"})
				}
				discoveredOnce = true
				reply(managedCatalogSpecPayload(liveSpec))
				continue
			}
			catalog := managedCatalog(t)
			if catalog == nil {
				return
			}
			if gatedCatalog {
				recordManagedWire(t, home, map[string]string{"method": "catalog/released"})
			}
			reply(catalog)
		case "mcpServerStatus/list":
			tools := map[string]any{}
			for tool, err := range client.Tools(t.Context(), nil) {
				require.NoError(t, err)
				tools[tool.Name] = tool
			}
			reply(map[string]any{"data": []any{map[string]any{
				"name": "subfleet", "runtimeStatus": "connected",
				"serverInfo": client.InitializeResult().ServerInfo, "tools": tools,
			}}})
		case framing.TurnStart:
			if trace || compactGate != nil {
				observation := managedInput(t, req.Method, p)
				if compactGate != nil {
					observation[compactionGuidanceKey] = hasCompactionGuidance(t, p)
				}
				recordManagedWire(t, home, observation)
			}
			turns++
			const turnID = "turn-%d"
			turn = fmt.Sprintf(turnID, turns)
			prompt = p["input"].([]any)[0].(map[string]any)["text"].(string)
			var outputGate *os.File
			if prompt == managedOutputStream {
				outputGate = openManagedOutputGate(t, home, managedOutputFIFO)
			}
			if prompt == managedHoldSteering {
				steerGate = openManagedOutputGate(t, home, managedSteeringFIFO)
			}
			reply(map[string]any{"turn": map[string]string{"id": turn}})
			managedUserItem(t, thread, turn, p)
			if outputGate != nil {
				managedOutputPhases(t, outputGate, thread, turn)
				continue
			}
			if compactGate != nil {
				if settleMemoryTurns && prompt == compactionHoldInput {
					managedMemoryToolArguments(t, thread, turn)
					managedMemoryStream(t, thread, turn)
				}
				managedCompactionAnswer(t, compactGate, thread, turn, prompt)
				continue
			}
			if settleMemoryTurns {
				if prompt == managedMemoryNoise {
					managedMemoryToolOutputs(t, thread, turn, home)
				}
				managedCompleteTurn(t, thread, turn, "ordinary reply")
				continue
			}
			switch prompt {
			case managedFailInterrupt:
				// Hold without producing events that could race the settlement write fault.
			case managedComplete, managedHoldImages, managedHoldSteering:
				answer = managedSelection(p)
				if prompt == managedComplete {
					managedCompleteTurn(t, thread, turn, answer)
				}
			default:
				if strings.HasPrefix(prompt, managedCompletePrefix) {
					managedCompleteTurn(t, thread, turn, prompt+" "+managedSelection(p))
					continue
				}
				managedAnswer(t, thread, turn, prompt)
			}
		case framing.ThreadCompactStart:
			require.NotNil(t, compactGate)
			require.Equal(t, map[string]any{framing.NativeThreadKey: thread}, p)
			turns++
			managedCompaction(t, home, thread, fmt.Sprintf(compactionTurnID, turns), reply)
		case framing.TurnSteer:
			if trace {
				recordManagedWire(t, home, managedInput(t, req.Method, p))
			}
			require.Equal(t, turn, p["expectedTurnId"])
			if prompt == managedHoldSteering && managedInput(t, req.Method, p)["text"] == managedDeclineSteer {
				codexFrame(
					t,
					map[string]any{
						"id":    req.ID,
						"error": map[string]any{"code": -32602, "message": "correction refused"},
					},
				)
				continue
			}
			reply(map[string]string{"turnId": turn})
			if prompt == managedHoldSteering {
				managedSteeringEchoGate(t, steerGate, thread, turn)
			}
			managedUserItem(t, thread, turn, p)
			managedCompleteTurn(t, thread, turn, answer)
		case managedUpdateSettings:
			reply(struct{}{})
			codexFrame(t, map[string]any{"method": managedSettingsUpdated, "params": map[string]any{
				"threadId": thread, "threadSettings": map[string]any{"model": p["model"], "effort": p["effort"]},
			}})
		case framing.TurnInterrupt:
			if prompt == managedFailInterrupt {
				managedRequestError(t, req.ID, managedInterruptRefused)
				// An independent natural completion ends the drain without changing the refusal.
				const completed = "completed"
				codexTerminal(t, thread, turn, completed, "")
				continue
			}
			reply(struct{}{})
			codexTerminal(t, thread, turn, "interrupted", "")
		default:
			t.Fatalf("unexpected method %s", req.Method)
		}
	}
	// Assert shutdown did not truncate the request stream.
	require.NoError(t, scanner.Err())
}

// managedSteeringEchoGate publishes progress after the ACK but defers the matching user echo.
func managedSteeringEchoGate(t *testing.T, gate *os.File, thread, turn string) {
	t.Helper()
	const item = "in-flight"
	codexItem(t, "item/started", thread, turn, codexMessage(item, "", "commentary"))
	awaitOutputPhase(t, gate, 'p')
	codexFrame(t, map[string]any{"method": framing.AgentDelta, "params": map[string]string{
		framing.NativeThreadKey: thread, "turnId": turn, "itemId": item, "delta": "answer while awaiting echo",
	}})
	awaitOutputPhase(t, gate, 'e')
}

// Managed fixture commands and settings methods drive the lifecycle without external models.
const (
	managedMemoryRepliesFile = "memory-replies"
	managedMemoryNoise       = "emit memory noise corpus"
	managedComplete          = "complete"
	managedHoldImages        = "hold-images"
	managedHoldSteering      = "hold steering evidence"
	managedDeclineSteer      = "decline correction"
	managedSteeringFIFO      = "managed-steering-echo"
	managedUpdateSettings    = "thread/settings/update"
	managedSettingsUpdated   = "thread/settings/updated"
	managedFailInterrupt     = "fail-interrupt"
	managedInterruptRefused  = "interrupt refused"
)

// Provisional probe controls are local to the fixture and never record the raw bridge proof.
const (
	managedResumeRefusalFile = "fail-provisional-resume"
	managedRejectedProofFile = "rejected-proof-digest"
	managedMissingThread     = "provisional thread not found"
	managedNativeThread      = "native"
	managedFreshThread       = "native-replacement"
)

// managedRequestError sends a correlated native error without exiting or settling the turn.
func managedRequestError(t *testing.T, id int, message string) {
	t.Helper()
	const internalError = -32603
	codexFrame(t, map[string]any{"id": id, "error": map[string]any{"code": internalError, "message": message}})
}

// rejectManagedResume consumes the case's one-shot refusal only when the named ID is probed.
func rejectManagedResume(t *testing.T, thread string) bool {
	t.Helper()
	home := os.Getenv("CODEX_HOME")
	marker := filepath.Join(home, managedResumeRefusalFile)
	missing, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	require.NoError(t, err)
	require.Equal(t, strings.TrimSpace(string(missing)), thread)
	require.NoError(t, os.Remove(marker))
	digest := managedProofDigest(t, home)
	require.NoError(t, os.WriteFile(filepath.Join(home, managedRejectedProofFile), digest[:], 0o600))
	return true
}

// checkManagedReplacement verifies a fresh thread opens with a rotated bridge proof after the refusal.
func checkManagedReplacement(t *testing.T) bool {
	t.Helper()
	home := os.Getenv("CODEX_HOME")
	path := filepath.Join(home, managedRejectedProofFile)
	before, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	require.NoError(t, err)
	after := managedProofDigest(t, home)
	require.NotEqual(t, before, after[:], "fresh fallback reused the rejected probe's proof")
	require.NoError(t, os.Remove(path))
	return true
}

// managedProofDigest reads the existing case-local bridge binding captured by the peer wrapper.
func managedProofDigest(t *testing.T, home string) [sha256.Size]byte {
	t.Helper()
	proof, err := os.ReadFile(filepath.Join(home, managedProofFile))
	require.NoError(t, err)
	require.NotEmpty(t, proof)
	return sha256.Sum256(proof)
}

// managedUserItem acknowledges the specific client message, including on steer.
func managedUserItem(t *testing.T, thread, turn string, p map[string]any) {
	t.Helper()
	const userPrefix = "user-"
	const userMessage = "userMessage"
	clientID := p["clientUserMessageId"].(string)
	codexItem(t, framing.ItemStarted, thread, turn, map[string]any{
		"type": userMessage, "id": userPrefix + clientID, "clientId": clientID, "content": p["input"],
	})
}

// managedSelection summarizes the actual start payload so tests can verify native delivery.
func managedSelection(p map[string]any) string {
	const imageKind, readback = "image", "model=%s effort=%s images=%d"
	images := 0
	for _, part := range p["input"].([]any) {
		if part.(map[string]any)["type"] == imageKind {
			images++
		}
	}
	return fmt.Sprintf(readback, p["model"], p["effort"], images)
}

// managedMemoryToolArguments provides a native call whose arguments differ from its result text.
func managedMemoryToolArguments(t *testing.T, thread, turn string) {
	t.Helper()
	item := map[string]any{
		"type": "mcpToolCall", "id": "memory-tool-args", "server": "catalog", "tool": "lookup",
		"arguments": map[string]any{
			"arg": "", "selector": "catalogneedle", "query": "first line\r\nsecond line", "secret": "sfo_test_canary",
		},
	}
	codexItem(t, framing.ItemStarted, thread, turn, item)
	item["status"] = "completed"
	item["result"] = map[string]any{"content": []map[string]string{{"type": "text", "text": "matched catalog entry"}}}
	codexItem(t, framing.ItemCompleted, thread, turn, item)
}

// managedMemoryStream emits a blank-start answer with two deltas before settlement is released.
func managedMemoryStream(t *testing.T, thread, turn string) {
	t.Helper()
	const item, phase = "answer", "final_answer"
	codexItem(t, framing.ItemStarted, thread, turn, codexMessage(item, "", phase))
	for _, chunk := range []string{"ordinary ", "reply"} {
		codexFrame(t, map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{
			"threadId": thread, "turnId": turn, "itemId": item, "delta": chunk,
		}})
	}
}

// managedMemoryToolOutputs emits settled reasoning and tool outputs to saturate the ranked candidate pool.
func managedMemoryToolOutputs(t *testing.T, thread, turn, cwd string) {
	t.Helper()
	codexItem(t, framing.ItemCompleted, thread, turn, map[string]any{
		"id":      "memory-thinking-0",
		"type":    "reasoning",
		"summary": []string{"Reasoning trace about очередь scheduling"},
	})
	const outputs, repeats = 20, 110
	for i := range outputs {
		item := watchCommand(cwd)
		item["id"] = fmt.Sprintf("memory-command-%d", i)
		codexItem(t, framing.ItemStarted, thread, turn, item)
		item["exitCode"], item["status"] = 0, "completed"
		item["aggregatedOutput"] = strings.Repeat("log diagnostic очередь recorded; ", repeats)
		codexItem(t, framing.ItemCompleted, thread, turn, item)
	}
}

// managedCompleteTurn emits an authoritative answer followed by a successful terminal observation.
func managedCompleteTurn(t *testing.T, thread, turn, answer string) {
	t.Helper()
	const item, phase, completed = "answer", "final_answer", "completed"
	codexItem(t, framing.ItemCompleted, thread, turn, codexMessage(item, answer, phase))
	codexTerminal(t, thread, turn, completed, "")
}

// managedAnswer keeps streamed items open until Stop or a separate failure.
func managedAnswer(t *testing.T, thread, turn, prompt string) {
	t.Helper()
	phase := "final_answer"
	if prompt == "commentary" {
		phase = "commentary"
	}
	body := ""
	if prompt == "snapshot" {
		body = "draft"
	}
	codexItem(t, "item/started", thread, turn, codexMessage("a", body, phase))
	if body == "" {
		codexFrame(t, map[string]any{"method": "item/agentMessage/delta", "params": map[string]string{
			"threadId": thread, "turnId": turn, "itemId": "a", "delta": "draft",
		}})
	}
	switch prompt {
	case "snapshot":
		codexFrame(t, map[string]any{"method": "error", "params": map[string]any{
			"threadId": thread, "turnId": turn, "error": map[string]string{"message": "warning"},
		}})
	case "completed":
		codexFrame(t, map[string]any{"method": "thread/tokenUsage/updated", "params": map[string]any{
			"threadId": thread, "turnId": turn, "tokenUsage": map[string]any{
				"last": map[string]int{
					"totalTokens": 123,
				},
				"total": map[string]int{
					"totalTokens":       999,
					"inputTokens":       800,
					"outputTokens":      199,
					"cachedInputTokens": 400,
				},
				"modelContextWindow": 1000,
			},
		}})
		codexItem(t, "item/completed", thread, turn, codexMessage("a", "complete", phase))
	default:
		return
	}
	codexTerminal(t, thread, turn, "failed", "")
}

// runManagedQuotaProbePeer answers one-shot quota probes on non-quota managed fixtures as API-key mode
// so unrelated stream-ordering tests stay free of failing probe noise.
func runManagedQuotaProbePeer(t *testing.T) {
	t.Helper()
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		switch req.Method {
		case "initialize":
			codexFrame(t, map[string]any{"id": req.ID, "result": struct{}{}})
		case "initialized":
		case framing.AccountRead:
			codexFrame(t, map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"account": map[string]any{"type": "apiKey"},
				},
			})
			return
		case "model/list":
			home := os.Getenv("CODEX_HOME")
			recordManagedProbe(t, home)
			spec, hasSpec := loadManagedCatalogSpec(t, home, managedProbeCatalogFile)
			if !hasSpec {
				codexFrame(t, map[string]any{"id": req.ID, "result": map[string]any{"data": []any{}}})
				return
			}
			if spec.Error != "" {
				managedRequestError(t, req.ID, os.ExpandEnv(spec.Error))
				return
			}
			codexFrame(t, map[string]any{"id": req.ID, "result": managedCatalogSpecPayload(spec)})
			return
		}
	}
	require.NoError(t, scanner.Err())
}
