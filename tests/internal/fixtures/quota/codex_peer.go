//go:build integration

package quota

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// Codex stub dispatch environment variables, profile names, modes, and protocol constants.
const (
	// CodexPeerDispatchEnv activates the Codex quota stub subprocess entry point in tests.
	CodexPeerDispatchEnv = "QUOTA_CODEX_FIXTURE_PEER"

	codexStateDirEnv = "QUOTA_FIXTURE_STATE_DIR"
	codexVersionLine = "codex-cli 0.179.0"

	profileDefault = "default"
	profileAPI     = "api"
	profileWork    = "work"

	codexAPIHomeDir  = "codex-api-home"
	codexWorkHomeDir = "codex-work-home"

	// ModeAPIKey classifies a Codex home as non-subscription API-key authentication.
	ModeAPIKey = "api_key"
	// ModeSignedOut simulates a signed-out Codex home returning account: null and an auth error.
	ModeSignedOut = "signed_out"
	// ModeWorkHealthy simulates a secondary ChatGPT Codex account with two quota windows.
	ModeWorkHealthy = "work_healthy"

	codexSignedOutCode    = -32001
	codexSignedOutMessage = "codex account authentication required to read rate limits"

	codexDefaultUsedPercent = 27
	codexPushUsedPercent    = 45
	codexWorkPrimaryUsed    = 10
	codexWorkSecondaryUsed  = 20
	codexFiveHourMins       = 300
	codexWeeklyMins         = 10080
	codexFiveHourResetUnix  = 1798704000
	codexWeeklyResetUnix    = 1798747200
	codexDefaultBalance     = "62238.3570750000"
	codexPushBalance        = "61000.00"
)

// RunCodexPeer serves Codex quota probes and optional delegated passive-push turns over stdio JSON-RPC.
func RunCodexPeer(t *testing.T) {
	t.Helper()
	stateDir := os.Getenv(codexStateDirEnv)
	require.NotEmpty(t, stateDir)
	profile := resolveCodexProfile(os.Getenv("CODEX_HOME"))

	if os.Getenv("SUBFLEET_SESSION_ID") != "" {
		runCodexDelegatedSession(t)
		return
	}
	runCodexQuotaProbe(t, stateDir, profile)
}

// resolveCodexProfile maps CODEX_HOME to a stable fixture profile key.
func resolveCodexProfile(codexHome string) string {
	switch filepath.Base(strings.TrimSpace(codexHome)) {
	case codexAPIHomeDir:
		return profileAPI
	case codexWorkHomeDir:
		return profileWork
	default:
		return profileDefault
	}
}

// runCodexQuotaProbe validates one-shot quota RPCs and replies according to the configured profile mode.
func runCodexQuotaProbe(t *testing.T, stateDir, profile string) {
	t.Helper()
	scanner := bufio.NewScanner(os.Stdin)
	mode := readTrimmedFile(t, codexModePath(stateDir, profile))

	for scanner.Scan() {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))
		appendLine(t, codexMethodsPath(stateDir, profile), req.Method)

		switch req.Method {
		case "initialize":
			require.Equal(t, map[string]any{"experimentalApi": true}, req.Params["capabilities"])
			writeCodexFrame(t, map[string]any{"id": req.ID, "result": map[string]any{"userAgent": "quota-fixture"}})
		case "initialized":
			require.Nil(t, req.ID)
		case "account/read":
			require.Equal(t, false, req.Params["refreshToken"])
			appendLine(t, codexProbesPath(stateDir, profile), "1")
			if mode == ModeGate {
				appendLine(t, codexEnteredPath(stateDir, profile), "1")
				waitCodexGate(t, codexGateFIFOPath(stateDir, profile))
				mode = readTrimmedFile(t, codexAfterGatePath(stateDir, profile))
			}
			writeCodexFrame(t, map[string]any{"id": req.ID, "result": codexAccountResult(mode)})
		case "account/rateLimits/read":
			exclude, ok := req.Params["excludeResetCreditDetails"].(bool)
			require.True(t, ok && exclude, "expected excludeResetCreditDetails=true")
			appendLine(t, codexExcludeDetailsPath(stateDir, profile), "true")
			writeCodexFrame(t, codexRateLimitsResponse(req.ID, mode))
		case "thread/start":
			appendLine(t, codexThreadStartPath(stateDir, profile), "1")
			t.Fatalf("unexpected thread/start during Codex quota probe")
		default:
			t.Fatalf("unexpected Codex quota probe RPC method: %s", req.Method)
		}
	}
	require.NoError(t, scanner.Err())
}

// runCodexDelegatedSession handles a short delegated turn that pushes account/rateLimits/updated.
func runCodexDelegatedSession(t *testing.T) {
	t.Helper()
	scanner := bufio.NewScanner(os.Stdin)
	threadID := "quota-push-" + os.Getenv("SUBFLEET_SESSION_ID")
	const turnID = "1"

	for scanner.Scan() {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &req))

		switch req.Method {
		case "initialize":
			writeCodexFrame(t, map[string]any{"id": req.ID, "result": map[string]any{"userAgent": "quota-fixture"}})
		case "initialized":
		case "thread/start":
			writeCodexFrame(t, map[string]any{"id": req.ID, "result": map[string]any{
				"thread": map[string]any{"id": threadID},
			}})
		case "turn/start":
			writeCodexFrame(t, map[string]any{"id": req.ID, "result": map[string]any{
				"turn": map[string]any{"id": turnID},
			}})
			writeCodexFrame(t, map[string]any{
				"method": "account/rateLimits/updated",
				"params": map[string]any{
					"rateLimits": map[string]any{
						"limitId": "codex",
						"primary": map[string]any{
							"usedPercent":        codexPushUsedPercent,
							"windowDurationMins": codexWeeklyMins,
							"resetsAt":           codexWeeklyResetUnix,
						},
						"credits": map[string]any{
							"hasCredits": true,
							"unlimited":  false,
							"balance":    codexPushBalance,
						},
						"planType": "prolite",
					},
				},
			})
			writeCodexFrame(t, map[string]any{
				"method": "turn/completed",
				"params": map[string]any{
					"threadId": threadID,
					"turn": map[string]any{
						"id":     turnID,
						"status": "completed",
						"items": []any{map[string]any{
							"type": "agentMessage",
							"id":   "msg-1",
							"text": "quota pushed",
						}},
					},
				},
			})
		default:
			t.Fatalf("unexpected delegated Codex RPC method: %s", req.Method)
		}
	}
	require.NoError(t, scanner.Err())
}

// codexAccountResult returns the account/read result matching the active fixture mode.
func codexAccountResult(mode string) map[string]any {
	switch mode {
	case ModeAPIKey:
		return map[string]any{"account": map[string]any{"type": "apiKey"}}
	case ModeSignedOut:
		return map[string]any{"account": nil}
	default:
		return map[string]any{"account": map[string]any{"type": "chatgpt"}}
	}
}

// codexRateLimitsResponse builds the account/rateLimits/read JSON-RPC reply for mode.
func codexRateLimitsResponse(id any, mode string) map[string]any {
	switch mode {
	case ModeSignedOut:
		return map[string]any{
			"id": id,
			"error": map[string]any{
				"code":    codexSignedOutCode,
				"message": codexSignedOutMessage,
			},
		}
	case ModeWorkHealthy:
		return map[string]any{
			"id": id,
			"result": map[string]any{
				"rateLimits": map[string]any{
					"limitId": "codex",
					"primary": map[string]any{
						"usedPercent":        codexWorkPrimaryUsed,
						"windowDurationMins": codexFiveHourMins,
						"resetsAt":           codexFiveHourResetUnix,
					},
					"secondary": map[string]any{
						"usedPercent":        codexWorkSecondaryUsed,
						"windowDurationMins": codexWeeklyMins,
						"resetsAt":           codexWeeklyResetUnix,
					},
					"planType": "plus",
				},
			},
		}
	default:
		return map[string]any{
			"id": id,
			"result": map[string]any{
				"rateLimits": map[string]any{
					"limitId": "codex",
					"primary": map[string]any{
						"usedPercent":        codexDefaultUsedPercent,
						"windowDurationMins": codexWeeklyMins,
						"resetsAt":           codexWeeklyResetUnix,
					},
					"credits": map[string]any{
						"hasCredits": true,
						"unlimited":  false,
						"balance":    codexDefaultBalance,
					},
					"planType": "prolite",
				},
			},
		}
	}
}

// waitCodexGate blocks until the test releases the Codex probe gate FIFO.
func waitCodexGate(t *testing.T, fifoPath string) {
	t.Helper()
	f, err := os.OpenFile(fifoPath, os.O_RDWR, 0)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	require.NoError(t, f.SetReadDeadline(time.Now().Add(harness.Timeout)))
	var buf [1]byte
	_, err = io.ReadFull(f, buf[:])
	require.NoError(t, err)
}

// writeCodexFrame writes one newline-delimited JSON-RPC frame to stdout.
func writeCodexFrame(t *testing.T, frame map[string]any) {
	t.Helper()
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	_, err = fmt.Fprintln(os.Stdout, string(raw))
	require.NoError(t, err)
}

// appendLine atomically appends a single line to path for invocation and protocol tracking.
func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, writeErr := fmt.Fprintln(f, line)
	closeErr := f.Close()
	require.NoError(t, writeErr)
	require.NoError(t, closeErr)
}

// readTrimmedFile reads a fixture state file and trims surrounding whitespace.
func readTrimmedFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return strings.TrimSpace(string(raw))
}

// codexModePath returns the active mode file path for one Codex fixture profile.
func codexModePath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".mode")
}

// codexAfterGatePath returns the post-gate mode file path for one Codex fixture profile.
func codexAfterGatePath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".after-gate")
}

// codexProbesPath returns the probe invocation log path for one Codex fixture profile.
func codexProbesPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".probes")
}

// codexEnteredPath returns the gate-entry log path for one Codex fixture profile.
func codexEnteredPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".entered")
}

// codexMethodsPath returns the recorded RPC method log path for one Codex fixture profile.
func codexMethodsPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".methods")
}

// codexExcludeDetailsPath returns the marker path confirming excludeResetCreditDetails was sent.
func codexExcludeDetailsPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".exclude-details")
}

// codexThreadStartPath returns the marker path recording unexpected thread/start probe calls.
func codexThreadStartPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".thread-start")
}

// codexGateFIFOPath returns the FIFO path gating one Codex fixture profile's probes.
func codexGateFIFOPath(stateDir, profile string) string {
	return filepath.Join(stateDir, "codex-"+profile+".fifo")
}
