//go:build integration

package pi

import (
	"context"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// fakePiServerScript implements a Node-based fake Pi RPC server driven by a state JSON file for launch-control tests.
const fakePiServerScript = `#!/usr/bin/env node
const fs = require('node:fs');
const readline = require('node:readline');

const args = process.argv.slice(2);
if (args[0] === '--version') {
  process.stdout.write('1.7.0\n');
  process.exit(0);
}

const statePath = process.env.FAKE_PI_STATE;
const argvPath = process.env.FAKE_PI_ARGV;
if (argvPath) {
  fs.writeFileSync(argvPath, JSON.stringify(args));
}
const invokePath = process.env.FAKE_PI_INVOCATIONS;
if (invokePath) {
  fs.appendFileSync(invokePath, JSON.stringify(args) + '\n');
}

// Enforce native Pi 1.12.0 CLI parsing for --api-key (separate token, requires --model).
let sawInlineKey = false;
let sawModel = false;
for (let i = 0; i < args.length; i++) {
  if (args[i].startsWith('--api-key=')) {
    process.stderr.write('unknown flag ' + args[i] + '\n');
    process.exit(2);
  }
  if (args[i] === '--api-key' && i + 1 < args.length) {
    if (args[i + 1]) sawInlineKey = true;
    i++;
  } else if (args[i] === '--model' && i + 1 < args.length) {
    if (args[i + 1]) sawModel = true;
    i++;
  } else if (args[i].startsWith('--model=')) {
    sawModel = true;
  }
}
if (sawInlineKey && !sawModel) {
  process.stderr.write('--api-key requires --model\n');
  process.exit(2);
}

function readState() {
  return JSON.parse(fs.readFileSync(statePath, 'utf8'));
}
function writeState(st) {
  fs.writeFileSync(statePath, JSON.stringify(st));
}

function flagValue(name) {
  let out = '';
  for (let i = 0; i < args.length; i++) {
    if (args[i] === name && i + 1 < args.length) {
      out = args[i + 1];
      i++;
    } else if (args[i].startsWith(name + '=')) {
      out = args[i].slice(name.length + 1);
    }
  }
  return out;
}

// Parse nonce and wakeCommand from the installed managed extension file.
let extPath = '';
for (let i = 0; i < args.length; i++) {
  if (args[i] === '--extension' && i + 1 < args.length) {
    const candidate = args[i + 1];
    if (candidate.endsWith('subfleet.js')) extPath = candidate;
    i++;
  }
}
const extSrc = fs.readFileSync(extPath, 'utf8');
const cfgLine = extSrc.split('\n')[0];
const cfg = JSON.parse(cfgLine.replace(/^const config = /, '').replace(/;$/, ''));

const sessionID = flagValue('--session-id');
const cliModel = flagValue('--model');
const cliThinking = flagValue('--thinking');
const st = readState();
if (st.preReadyExitModel && cliModel === st.preReadyExitModel) {
  const fallbackMsg = 'Model "' + cliModel + '" not found. Use --list-models to see available models.';
  process.stderr.write((st.preReadyExitStderr || fallbackMsg) + '\n');
  process.exit(1);
}
if (!st.ignoreArgvSelection) {
  if (cliModel) {
    const parts = cliModel.split('/');
    if (parts.length === 2) {
      st.currentModel = { provider: parts[0], id: parts[1], input: st.currentModel.input || ['text'] };
    }
  }
  if (cliThinking) {
    st.currentThinking = cliThinking;
  }
  writeState(st);
}

// Emit readiness report matching the extension nonce and wake command.
const readiness = {
  type: 'readiness',
  nonce: cfg.nonce,
  tools: ['mcp__subfleet__init'],
  deferred: [],
  private_wait: false,
  wake_command: cfg.wakeCommand,
};
process.stdout.write(JSON.stringify({
  type: 'extension_ui_request',
  method: 'notify',
  notifyType: 'info',
  message: JSON.stringify(readiness),
}) + '\n');

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on('line', (line) => {
  if (!line.trim()) return;
  const cmd = JSON.parse(line);
  const cur = readState();
  const reply = (ok, data, err) => {
    const msg = { type: 'response', id: cmd.id, command: cmd.type, success: ok };
    if (data !== undefined) msg.data = data;
    if (err !== undefined) msg.error = err;
    process.stdout.write(JSON.stringify(msg) + '\n');
  };
  switch (cmd.type) {
    case 'get_state':
      reply(true, {
        sessionId: sessionID,
        sessionFile: cur.sessionFile,
        messageCount: cur.messageCount || 0,
        isStreaming: false,
        pendingMessageCount: 0,
        isCompacting: false,
        model: cur.currentModel,
        thinkingLevel: cur.currentThinking || '',
      });
      break;
    case 'get_available_models':
      if (cur.exitModelsStderr) {
        process.stderr.write(cur.exitModelsStderr + '\n');
        process.exit(2);
      } else if (cur.failModels) {
        reply(false, undefined, cur.failModels);
      } else {
        reply(true, { models: cur.models });
      }
      break;
    case 'get_available_thinking_levels':
      if (cur.failLevels) {
        reply(false, undefined, cur.failLevels);
      } else {
        reply(true, { levels: cur.levels || [] });
      }
      break;
    case 'get_commands':
      if (cur.failCommands) {
        reply(false, undefined, cur.failCommands);
      } else {
        const cmds = [{ name: cfg.wakeCommand, source: 'extension', description: 'wake' }];
        for (const extra of cur.commands || []) cmds.push(extra);
        reply(true, { commands: cmds });
      }
      break;
    case 'get_session_stats':
      reply(true, {});
      break;
    case 'set_model':
      if (cur.failSetModel) {
        reply(false, undefined, cur.failSetModel);
      } else {
        if (!cur.clampSetModel) {
          const found = (cur.models || []).find((m) => m.provider === cmd.provider && m.id === cmd.modelId);
          cur.currentModel = found || { provider: cmd.provider, id: cmd.modelId, input: ['text'] };
          writeState(cur);
        }
        reply(true, {});
      }
      break;
    case 'set_thinking_level':
      if (cur.failSetThinking) {
        reply(false, undefined, cur.failSetThinking);
      } else {
        if (!cur.clampThinking) {
          cur.currentThinking = cmd.level;
          writeState(cur);
        }
        reply(true, {});
      }
      break;
    default:
      reply(true, {});
  }
});
`

// fakePiState configures the fake Pi RPC server's responses across test steps.
type fakePiState struct {
	// SessionFile is the persisted session path reported by get_state.
	SessionFile string `json:"sessionFile"`
	// MessageCount is the loaded message count reported by get_state.
	MessageCount int `json:"messageCount"`
	// IgnoreArgvSelection keeps currentModel/currentThinking fixed to simulate fallback or clamping.
	IgnoreArgvSelection bool `json:"ignoreArgvSelection,omitempty"`
	// CurrentModel is the active model returned by get_state.
	CurrentModel map[string]any `json:"currentModel"`
	// CurrentThinking is the active thinking level returned by get_state.
	CurrentThinking string `json:"currentThinking"`
	// Models is the catalog returned by get_available_models.
	Models []map[string]any `json:"models"`
	// Levels is the active thinking level list returned by get_available_thinking_levels.
	Levels []string `json:"levels,omitempty"`
	// PreReadyExitModel causes the fake CLI to exit non-zero before readiness when --model matches this value.
	PreReadyExitModel string `json:"preReadyExitModel,omitempty"`
	// PreReadyExitStderr overrides the stderr line emitted before exiting for PreReadyExitModel.
	PreReadyExitStderr string `json:"preReadyExitStderr,omitempty"`
	// ExitModelsStderr causes get_available_models to write this text to stderr and exit non-zero.
	ExitModelsStderr string `json:"exitModelsStderr,omitempty"`
	// FailModels forces get_available_models to return an RPC refusal with this message.
	FailModels string `json:"failModels,omitempty"`
	// FailLevels forces get_available_thinking_levels to return an RPC refusal with this message.
	FailLevels string `json:"failLevels,omitempty"`
	// FailCommands forces get_commands to return an RPC refusal with this message.
	FailCommands string `json:"failCommands,omitempty"`
	// FailSetModel forces set_model to return an RPC refusal with this message.
	FailSetModel string `json:"failSetModel,omitempty"`
	// ClampThinking causes set_thinking_level to succeed without changing currentThinking.
	ClampThinking bool `json:"clampThinking,omitempty"`
}

// eventRecorder acknowledges driver barrier events and records published CapabilitiesChanged and loss events.
type eventRecorder struct {
	// ch receives driver events from the Pi handle.
	ch chan executionuc.DriverEvent
	// mu protects caps and losses.
	mu sync.Mutex
	// caps stores published capability snapshots in arrival order.
	caps []chat.Capabilities
	// losses stores observed ProcessExit and ObservationLost events.
	losses []executionuc.DriverEvent
	// lossCh signals when a ProcessExit or ObservationLost event arrives.
	lossCh chan executionuc.DriverEvent
}

// newEventRecorder starts a background consumer that acknowledges barrier events until the test finishes.
func newEventRecorder(t *testing.T) *eventRecorder {
	t.Helper()
	rec := &eventRecorder{
		ch:     make(chan executionuc.DriverEvent, 32),
		mu:     sync.Mutex{},
		caps:   nil,
		losses: nil,
		lossCh: make(chan executionuc.DriverEvent, 8),
	}
	done := make(chan struct{})
	ctx := t.Context()
	go func() {
		defer close(done)
		for {
			select {
			case ev := <-rec.ch:
				if ev.Kind == executionuc.CapabilitiesChanged {
					rec.mu.Lock()
					rec.caps = append(rec.caps, ev.Capabilities)
					rec.mu.Unlock()
				} else if ev.Kind == executionuc.ProcessExit || ev.Kind == executionuc.ObservationLost {
					rec.mu.Lock()
					rec.losses = append(rec.losses, ev)
					rec.mu.Unlock()
					select {
					case rec.lossCh <- ev:
					default:
					}
				}
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() { <-done })
	return rec
}

// take returns and clears all CapabilitiesChanged events observed so far.
func (r *eventRecorder) take() []chat.Capabilities {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.caps
	r.caps = nil
	return out
}

// lossCount returns how many loss events have been observed so far.
func (r *eventRecorder) lossCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.losses)
}

// awaitLoss waits for the next ProcessExit or ObservationLost event.
func (r *eventRecorder) awaitLoss(t *testing.T) executionuc.DriverEvent {
	t.Helper()
	select {
	case ev := <-r.lossCh:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Pi loss event")
		return executionuc.DriverEvent{}
	}
}

// TestPiLaunchOverrideAndRefreshControls verifies launch overrides, inline API keys, live refresh, and mismatch errors.
func TestPiLaunchOverrideAndRefreshControls(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-pi")
	require.NoError(t, testfs.WriteExecutable(bin, []byte(fakePiServerScript)))
	svc := New()

	defaultModels := []map[string]any{
		{
			"provider":  "anthropic",
			"id":        "claude-sonnet-4",
			"input":     []string{"text", "image"},
			"reasoning": true,
		},
		{
			"provider":  "anthropic",
			"id":        "claude-opus-4",
			"input":     []string{"text"},
			"reasoning": true,
		},
		{
			"provider":  "openai",
			"id":        "gpt-5",
			"input":     []string{"text"},
			"reasoning": true,
		},
		{
			"provider":  "local",
			"id":        "model-only",
			"input":     []string{"text"},
			"reasoning": true,
			"thinkingLevelMap": map[string]any{
				"off": nil, "minimal": nil, "low": nil, "medium": nil, "high": nil,
			},
		},
	}

	writeStateFile := func(t *testing.T, path string, st fakePiState) {
		t.Helper()
		raw, err := json.Marshal(st)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, raw, 0o600))
	}

	openManaged := func(
		t *testing.T,
		staticModel, staticThinking string,
		extraArgs []string,
		env map[string]string,
		backendID string,
		override mo.Option[chat.Selection],
		statePath, argvPath string,
	) (executionuc.AgentHandle, *eventRecorder, error) {
		t.Helper()
		mergedEnv := map[string]string{
			"FAKE_PI_STATE": statePath,
			"FAKE_PI_ARGV":  argvPath,
		}
		maps.Copy(mergedEnv, env)
		settings := executionuc.ManagedSettings{
			Choice: config.ManagedOrchestrator{
				Backend:        "pi",
				Model:          staticModel,
				Thinking:       staticThinking,
				Instructions:   "",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
			Backend: config.Backend{
				Driver:    driver.PiRPC,
				Profile:   "",
				Bin:       bin,
				ExtraArgs: extraArgs,
				Env:       mergedEnv,
				Settings:  []byte("{}"),
			},
			ServerSettings: nil,
			IdleTTLSeconds: 0,
			ManagedAgent:   "",
			LaunchOverride: override,
		}
		prepared, err := svc.PrepareManaged(t.Context(), settings, dir)
		require.NoError(t, err)
		rec := newEventRecorder(t)
		open := executionuc.ManagedOpen{
			DaemonURL: "http://127.0.0.1:4312",
			Request: executionuc.LaunchRequest{
				ID:           "session-1",
				SessionUsage: mo.None[execution.SessionUsage](),
				Agent:        "pi",
				PhysicalCWD:  dir,
				BackendID:    backendID,
				Epoch:        1,
				AttemptID:    0,
				Depth:        0,
				Observation:  "",
			},
			Proof:          "launch-proof-secret",
			RetryProof:     nil,
			ListedTools:    func(context.Context) ([]string, error) { return []string{"init"}, nil },
			Guidance:       "managed guidance",
			LaunchOverride: override,
		}
		h, openErr := svc.OpenManaged(t.Context(), prepared, open, rec.ch)
		return h, rec, openErr
	}

	t.Run("fresh override without inline key passes argv and tolerates fallback", func(t *testing.T) {
		t.Parallel()
		subDir := t.TempDir()
		statePath := filepath.Join(subDir, "state.json")
		argvPath := filepath.Join(subDir, "argv.json")
		sessionFile := filepath.Join(subDir, "session.jsonl")
		require.NoError(t, os.WriteFile(sessionFile, []byte("{}\n"), 0o600))

		// Arrange a Pi CLI that falls back to anthropic/claude-sonnet-4 when asked for retired/model.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: true,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "medium",
			Models:              defaultModels,
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})

		// Act by opening with a stale LaunchOverride.
		h, events, err := openManaged(
			t,
			"anthropic/claude-sonnet-4", "high",
			nil, nil, "",
			mo.Some(chat.Selection{
				Model:    "retired/model",
				Thinking: "xhigh",
			}),
			statePath, argvPath,
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, h.Close()) })

		// Assert argv carried the launch override and live CapabilitiesChanged reported the fallback.
		rawArgv, readErr := os.ReadFile(argvPath)
		require.NoError(t, readErr)
		var argv []string
		require.NoError(t, json.Unmarshal(rawArgv, &argv))
		require.Contains(t, argv, "--model")
		require.Contains(t, argv, "retired/model")
		require.Contains(t, argv, "--thinking")
		require.Contains(t, argv, "xhigh")
		caps := events.take()
		require.NotEmpty(t, caps)
		last := caps[len(caps)-1]
		require.Equal(
			t,
			mo.Some(chat.Selection{
				Model:    "anthropic/claude-sonnet-4",
				Thinking: "medium",
			}),
			last.Effective,
		)
		require.False(t, last.Provisional)
		require.True(t, last.ImageKnown)

		// Assert zero-message check remains strict even with LaunchOverride.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        2,
			IgnoreArgvSelection: true,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "medium",
			Models:              defaultModels,
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		badHandle, _, badErr := openManaged(
			t,
			"anthropic/claude-sonnet-4", "high",
			nil, nil, "",
			mo.Some(chat.Selection{
				Model:    "retired/model",
				Thinking: "xhigh",
			}),
			statePath, argvPath,
		)
		require.Nil(t, badHandle)
		require.ErrorContains(t, badErr, "already has history")
	})

	for _, keyCase := range []struct {
		name      string
		extraArgs []string
	}{
		{name: "separate api-key", extraArgs: []string{"--api-key", "inline-secret-sep"}},
		{name: "attached api-key", extraArgs: []string{"--api-key=inline-secret-eq"}},
	} {
		t.Run("fresh override with "+keyCase.name, func(t *testing.T) {
			t.Parallel()
			subDir := t.TempDir()
			statePath := filepath.Join(subDir, "state.json")
			argvPath := filepath.Join(subDir, "argv.json")
			sessionFile := filepath.Join(subDir, "session.jsonl")
			require.NoError(t, os.WriteFile(sessionFile, []byte("{}\n"), 0o600))

			// Arrange inline-key pinned model and same-provider supported override.
			writeStateFile(t, statePath, fakePiState{
				SessionFile:         sessionFile,
				MessageCount:        0,
				IgnoreArgvSelection: false,
				CurrentModel:        defaultModels[0],
				CurrentThinking:     "high",
				Models:              defaultModels,
				Levels:              nil,
				PreReadyExitModel:   "",
				PreReadyExitStderr:  "",
				ExitModelsStderr:    "",
				FailModels:          "",
				FailLevels:          "",
				FailCommands:        "",
				FailSetModel:        "",
				ClampThinking:       false,
			})

			// Act by opening with a supported override under the bound anthropic provider.
			h, events, err := openManaged(
				t,
				"anthropic/claude-sonnet-4", "high",
				keyCase.extraArgs, nil, "",
				mo.Some(chat.Selection{
					Model:    "anthropic/claude-opus-4",
					Thinking: "medium",
				}),
				statePath, argvPath,
			)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, h.Close()) })

			// Assert argv kept the pinned static model while RPC applied the same-provider override.
			rawArgv, readErr := os.ReadFile(argvPath)
			require.NoError(t, readErr)
			require.Contains(t, string(rawArgv), "anthropic/claude-sonnet-4")
			require.NotContains(t, string(rawArgv), "anthropic/claude-opus-4")
			caps := events.take()
			require.NotEmpty(t, caps)
			require.Equal(
				t,
				mo.Some(chat.Selection{
					Model:    "anthropic/claude-opus-4",
					Thinking: "medium",
				}),
				caps[len(caps)-1].Effective,
			)

			// Act with an override on a different available provider (openai/gpt-5).
			writeStateFile(t, statePath, fakePiState{
				SessionFile:         sessionFile,
				MessageCount:        0,
				IgnoreArgvSelection: false,
				CurrentModel:        defaultModels[0],
				CurrentThinking:     "high",
				Models:              defaultModels,
				Levels:              nil,
				PreReadyExitModel:   "",
				PreReadyExitStderr:  "",
				ExitModelsStderr:    "",
				FailModels:          "",
				FailLevels:          "",
				FailCommands:        "",
				FailSetModel:        "",
				ClampThinking:       false,
			})
			h2, events2, err2 := openManaged(
				t,
				"anthropic/claude-sonnet-4", "high",
				keyCase.extraArgs, nil, "",
				mo.Some(chat.Selection{
					Model:    "openai/gpt-5",
					Thinking: "low",
				}),
				statePath, argvPath,
			)
			require.NoError(t, err2)
			t.Cleanup(func() { require.NoError(t, h2.Close()) })

			// Assert argv kept the pinned static model with separate --api-key and RPC applied the cross-provider override.
			rawArgv2, readErr2 := os.ReadFile(argvPath)
			require.NoError(t, readErr2)
			require.Contains(t, string(rawArgv2), "anthropic/claude-sonnet-4")
			require.NotContains(t, string(rawArgv2), "openai/gpt-5")
			caps2 := events2.take()
			require.NotEmpty(t, caps2)
			require.Equal(
				t,
				mo.Some(chat.Selection{
					Model:    "openai/gpt-5",
					Thinking: "low",
				}),
				caps2[len(caps2)-1].Effective,
			)

			// Act with an unsupported override under inline key.
			writeStateFile(t, statePath, fakePiState{
				SessionFile:         sessionFile,
				MessageCount:        0,
				IgnoreArgvSelection: false,
				CurrentModel:        defaultModels[0],
				CurrentThinking:     "high",
				Models:              defaultModels,
				Levels:              nil,
				PreReadyExitModel:   "",
				PreReadyExitStderr:  "",
				ExitModelsStderr:    "",
				FailModels:          "",
				FailLevels:          "",
				FailCommands:        "",
				FailSetModel:        "",
				ClampThinking:       false,
			})
			h3, events3, err3 := openManaged(
				t,
				"anthropic/claude-sonnet-4", "high",
				keyCase.extraArgs, nil, "",
				mo.Some(chat.Selection{
					Model:    "retired/gone",
					Thinking: "high",
				}),
				statePath, argvPath,
			)
			require.NoError(t, err3)
			t.Cleanup(func() { require.NoError(t, h3.Close()) })

			// Assert unsupported override was left unapplied for safe hold on the pinned model.
			caps3 := events3.take()
			require.NotEmpty(t, caps3)
			require.Equal(
				t,
				mo.Some(chat.Selection{
					Model:    "anthropic/claude-sonnet-4",
					Thinking: "high",
				}),
				caps3[len(caps3)-1].Effective,
			)
		})
	}

	t.Run(
		"pre-readiness exit on stale LaunchOverride retries once on defaults and never retries auth failure",
		func(t *testing.T) {
			t.Parallel()
			subDir := t.TempDir()
			statePath := filepath.Join(subDir, "state.json")
			argvPath := filepath.Join(subDir, "argv.json")
			invokePath := filepath.Join(subDir, "invocations.jsonl")
			sessionFile := filepath.Join(subDir, "session.jsonl")
			require.NoError(t, os.WriteFile(sessionFile, []byte("{}\n"), 0o600))

			// Arrange a fake Pi CLI that exits non-zero before RPC when passed --model retired/model, and succeeds on defaults.
			writeStateFile(t, statePath, fakePiState{
				SessionFile:         sessionFile,
				MessageCount:        0,
				IgnoreArgvSelection: false,
				CurrentModel:        defaultModels[0],
				CurrentThinking:     "medium",
				Models:              defaultModels,
				Levels:              nil,
				PreReadyExitModel:   "retired/model",
				PreReadyExitStderr:  `Model "retired/model" not found. Use --list-models to see available models.`,
				ExitModelsStderr:    "",
				FailModels:          "",
				FailLevels:          "",
				FailCommands:        "",
				FailSetModel:        "",
				ClampThinking:       false,
			})
			settings := executionuc.ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "pi",
					Model:          "anthropic/claude-sonnet-4",
					Thinking:       "high",
					Instructions:   "",
					Tools:          mo.None[[]string](),
					ExcludeTools:   mo.None[[]string](),
					MaxWaitSeconds: mo.None[int](),
				},
				Backend: config.Backend{
					Driver:    driver.PiRPC,
					Profile:   "",
					Bin:       bin,
					ExtraArgs: nil,
					Env: map[string]string{
						"FAKE_PI_STATE":       statePath,
						"FAKE_PI_ARGV":        argvPath,
						"FAKE_PI_INVOCATIONS": invokePath,
						"ANTHROPIC_API_KEY":   "retry-env-secret",
					},
					Settings: []byte("{}"),
				},
				ServerSettings: nil,
				IdleTTLSeconds: 0,
				ManagedAgent:   "",
				LaunchOverride: mo.Some(chat.Selection{
					Model:    "retired/model",
					Thinking: "xhigh",
				}),
			}
			prepared, err := svc.PrepareManaged(t.Context(), settings, dir)
			require.NoError(t, err)
			rec := newEventRecorder(t)
			proofRotations := 0
			open := executionuc.ManagedOpen{
				DaemonURL: "http://127.0.0.1:4312",
				Request: executionuc.LaunchRequest{
					ID:           "session-retry",
					SessionUsage: mo.None[execution.SessionUsage](),
					Agent:        "pi",
					PhysicalCWD:  dir,
					BackendID:    "",
					Epoch:        1,
					AttemptID:    0,
					Depth:        0,
					Observation:  "",
				},
				Proof: "initial-proof",
				RetryProof: func() (string, bool) {
					proofRotations++
					return "rotated-proof", true
				},
				ListedTools: func(context.Context) ([]string, error) { return []string{"init"}, nil },
				Guidance:    "managed guidance",
				LaunchOverride: mo.Some(chat.Selection{
					Model:    "retired/model",
					Thinking: "xhigh",
				}),
			}

			// Act: open with the stale LaunchOverride.
			h, openErr := svc.OpenManaged(t.Context(), prepared, open, rec.ch)

			// Assert proof rotated once, attempt 2 omitted selector flags, no premature loss fired, and caps published.
			require.NoError(t, openErr)
			t.Cleanup(func() { require.NoError(t, h.Close()) })
			require.Equal(t, 1, proofRotations)
			require.Equal(t, 0, rec.lossCount())
			rawInvokes, readErr := os.ReadFile(invokePath)
			require.NoError(t, readErr)
			lines := strings.Split(strings.TrimSpace(string(rawInvokes)), "\n")
			require.Len(t, lines, 2)
			require.Contains(t, lines[0], "retired/model")
			require.NotContains(t, lines[1], "--model")
			require.NotContains(t, lines[1], "--thinking")
			caps := rec.take()
			require.NotEmpty(t, caps)
			require.Equal(t, mo.Some(chat.Selection{
				Model:    "anthropic/claude-sonnet-4",
				Thinking: "medium",
			}), caps[len(caps)-1].Effective)

			// Arrange negative case: pre-readiness auth failure mentioning model and configured secret.
			authInvokePath := filepath.Join(subDir, "auth-invocations.jsonl")
			writeStateFile(t, statePath, fakePiState{
				SessionFile:         sessionFile,
				MessageCount:        0,
				IgnoreArgvSelection: false,
				CurrentModel:        defaultModels[0],
				CurrentThinking:     "medium",
				Models:              defaultModels,
				Levels:              nil,
				PreReadyExitModel:   "retired/model",
				PreReadyExitStderr:  "HTTP 401 Unauthorized for model retired/model with retry-env-secret",
				ExitModelsStderr:    "",
				FailModels:          "",
				FailLevels:          "",
				FailCommands:        "",
				FailSetModel:        "",
				ClampThinking:       false,
			})
			settings.Backend.Env["FAKE_PI_INVOCATIONS"] = authInvokePath
			preparedAuth, err := svc.PrepareManaged(t.Context(), settings, dir)
			require.NoError(t, err)
			authRec := newEventRecorder(t)
			authRotations := 0
			open.RetryProof = func() (string, bool) {
				authRotations++
				return "unexpected-proof", true
			}

			// Act: attempt open on auth failure.
			authHandle, authErr := svc.OpenManaged(t.Context(), preparedAuth, open, authRec.ch)

			// Assert: auth failure does NOT retry, does not rotate proof, and redacts secrets.
			require.Nil(t, authHandle)
			require.Error(t, authErr)
			require.Equal(t, 0, authRotations)
			require.NotContains(t, authErr.Error(), "retry-env-secret")
			rawAuthInvokes, err := os.ReadFile(authInvokePath)
			require.NoError(t, err)
			require.Len(t, strings.Split(strings.TrimSpace(string(rawAuthInvokes)), "\n"), 1)
		})

	t.Run("saved resume never replays LaunchOverride", func(t *testing.T) {
		t.Parallel()
		subDir := t.TempDir()
		statePath := filepath.Join(subDir, "state.json")
		argvPath := filepath.Join(subDir, "argv.json")
		savedID := uuid.NewString()
		sessionFile := filepath.Join(subDir, savedID+".jsonl")
		header := map[string]any{
			"type":      "session",
			"id":        savedID,
			"cwd":       dir,
			"timestamp": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
		}
		rawHeader, err := json.Marshal(header)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(sessionFile, append(rawHeader, '\n'), 0o600))
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        2,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels,
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})

		// Act by resuming with LaunchOverride set.
		h, events, err := openManaged(
			t,
			"anthropic/claude-sonnet-4", "high",
			nil, nil, savedID,
			mo.Some(chat.Selection{
				Model:    "openai/gpt-5",
				Thinking: "low",
			}),
			statePath, argvPath,
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, h.Close()) })

		// Assert argv did not replay override and effective selection stayed on resumed model.
		rawArgv, readErr := os.ReadFile(argvPath)
		require.NoError(t, readErr)
		require.NotContains(t, string(rawArgv), "openai/gpt-5")
		caps := events.take()
		require.NotEmpty(t, caps)
		require.Equal(
			t,
			mo.Some(chat.Selection{
				Model:    "anthropic/claude-sonnet-4",
				Thinking: "high",
			}),
			caps[len(caps)-1].Effective,
		)
	})

	t.Run("live refresh, removed effective model, SelectSettings mismatch, and preflight drift", func(t *testing.T) {
		t.Parallel()
		subDir := t.TempDir()
		statePath := filepath.Join(subDir, "state.json")
		argvPath := filepath.Join(subDir, "argv.json")
		sessionFile := filepath.Join(subDir, "session.jsonl")
		require.NoError(t, os.WriteFile(sessionFile, []byte("{}\n"), 0o600))
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[:2],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})

		h, events, err := openManaged(
			t,
			"anthropic/claude-sonnet-4", "high",
			[]string{"--api-key=refresh-inline-secret"},
			map[string]string{"ANTHROPIC_API_KEY": "refresh-env-secret"},
			"",
			mo.None[chat.Selection](),
			statePath, argvPath,
		)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, h.Close()) })
		_ = events.take()

		refresher, ok := h.(executionuc.ManagedRefresher)
		require.True(t, ok)
		require.True(t, refresher.SupportsLiveRefresh())

		// Act: RefreshCapabilities when unchanged returns nil without emitting CapabilitiesChanged.
		require.NoError(t, refresher.RefreshCapabilities(t.Context()))
		require.Empty(t, events.take())

		// Act: RefreshCapabilities when catalog changes AND removes current Effective model!
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:], // anthropic/claude-sonnet-4 removed!
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		require.NoError(t, refresher.RefreshCapabilities(t.Context()))
		caps := events.take()
		require.Len(t, caps, 1)
		require.False(t, caps[0].Provisional)
		require.True(t, caps[0].ImageKnown)
		require.Equal(
			t,
			mo.Some(chat.Selection{
				Model:    "anthropic/claude-sonnet-4",
				Thinking: "high",
			}),
			caps[0].Effective,
		)
		require.True(t, caps[0].Images["anthropic/claude-sonnet-4"].Supported)
		require.False(t, caps[0].HasModel("anthropic/claude-sonnet-4"))

		// Act: RefreshCapabilities RPC failure redacts secrets and preserves prior state.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "auth failed for refresh-env-secret and refresh-inline-secret Bearer tok-99",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		refreshErr := refresher.RefreshCapabilities(t.Context())
		require.Error(t, refreshErr)
		require.NotContains(t, refreshErr.Error(), "refresh-env-secret")
		require.NotContains(t, refreshErr.Error(), "refresh-inline-secret")
		require.NotContains(t, refreshErr.Error(), "tok-99")
		require.Empty(t, events.take())

		// Act: RefreshCapabilities propagates non-command refusal from get_available_thinking_levels cleanly.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "internal thinking failure for refresh-env-secret",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		levelErr := refresher.RefreshCapabilities(t.Context())
		require.Error(t, levelErr)
		require.NotContains(t, levelErr.Error(), "refresh-env-secret")
		require.Empty(t, events.take())

		// Act: RefreshCapabilities tolerates explicit Unknown command for get_available_thinking_levels.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "Unknown command: get_available_thinking_levels",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		require.NoError(t, refresher.RefreshCapabilities(t.Context()))

		// Restore catalog without current model and verify get_commands failure redacts secrets without emitting caps.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "commands boom refresh-env-secret",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		cmdErr := refresher.RefreshCapabilities(t.Context())
		require.Error(t, cmdErr)
		require.NotContains(t, cmdErr.Error(), "refresh-env-secret")
		require.Empty(t, events.take())

		// Restore working catalog (still missing current Effective model) and test SelectSettings.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[0],
			CurrentThinking:     "high",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		selector := h.(executionuc.ManagedSelector)

		// Unsupported target returns SelectionMismatchError.
		err = selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "retired/gone",
			Thinking: "high",
		})
		var mismatch executionuc.SelectionMismatchError
		require.ErrorAs(t, err, &mismatch)

		// Repair away from removed effective model to a ModelOnly model (Thinking == "").
		require.NoError(
			t,
			selector.SelectSettings(t.Context(), chat.Selection{
				Model:    "local/model-only",
				Thinking: "",
			}),
		)
		repairedCaps := events.take()
		require.NotEmpty(t, repairedCaps)
		require.Equal(t, "local/model-only", repairedCaps[len(repairedCaps)-1].Effective.OrEmpty().Model)

		// set_model selection refusal wraps in SelectionMismatchError with redacted Reason and Cause.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[3],
			CurrentThinking:     "",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "Model not found for refresh-env-secret and refresh-inline-secret",
			ClampThinking:       false,
		})
		err = selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "openai/gpt-5",
			Thinking: "high",
		})
		require.ErrorAs(t, err, &mismatch)
		require.NotContains(t, mismatch.Error(), "refresh-env-secret")
		require.NotContains(t, mismatch.Error(), "refresh-inline-secret")
		require.NotContains(t, mismatch.Reason, "refresh-env-secret")
		require.NotContains(t, mismatch.Reason, "refresh-inline-secret")

		// Unrelated set_model refusal (permission denied) does NOT wrap in SelectionMismatchError and redacts secrets.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[3],
			CurrentThinking:     "",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "permission denied while switching with refresh-env-secret",
			ClampThinking:       false,
		})
		permErr := selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "openai/gpt-5",
			Thinking: "high",
		})
		require.Error(t, permErr)
		var notMismatch executionuc.SelectionMismatchError
		require.NotErrorAs(t, permErr, &notMismatch)
		require.NotContains(t, permErr.Error(), "refresh-env-secret")

		// Readback mismatch (clamped thinking) wraps in SelectionMismatchError after publishing capabilities.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[2],
			CurrentThinking:     "low",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       true,
		})
		err = selector.SelectSettings(t.Context(), chat.Selection{
			Model:    "openai/gpt-5",
			Thinking: "high",
		})
		require.ErrorAs(t, err, &mismatch)
		_ = events.take()

		// Preflight effective-selection drift in SubmitManaged wraps in SelectionMismatchError.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[1], // drifted away from openai/gpt-5!
			CurrentThinking:     "medium",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		submitErr := h.Submit(t.Context(), executionuc.Input{
			AttemptID: 1,
			Text:      "hello",
			Images:    nil,
			Trailing:  nil,
			Context:   "guidance",
		}, false)
		require.ErrorAs(t, submitErr, &mismatch)

		// Live process exit during RefreshCapabilities redacts stderr secrets on both returned error and DriverEvent.
		writeStateFile(t, statePath, fakePiState{
			SessionFile:         sessionFile,
			MessageCount:        0,
			IgnoreArgvSelection: false,
			CurrentModel:        defaultModels[1],
			CurrentThinking:     "medium",
			Models:              defaultModels[1:],
			Levels:              nil,
			PreReadyExitModel:   "",
			PreReadyExitStderr:  "",
			ExitModelsStderr:    "fatal crash with refresh-env-secret and refresh-inline-secret Bearer crash-tok-7",
			FailModels:          "",
			FailLevels:          "",
			FailCommands:        "",
			FailSetModel:        "",
			ClampThinking:       false,
		})
		crashErr := refresher.RefreshCapabilities(t.Context())
		lossEv := events.awaitLoss(t)
		require.Error(t, crashErr)
		require.NotContains(t, crashErr.Error(), "refresh-env-secret")
		require.NotContains(t, crashErr.Error(), "refresh-inline-secret")
		require.NotContains(t, crashErr.Error(), "crash-tok-7")
		require.Equal(t, executionuc.ProcessExit, lossEv.Kind)
		require.Error(t, lossEv.Cause)
		require.Contains(t, lossEv.Cause.Error(), "fatal crash")
		require.NotContains(t, lossEv.Cause.Error(), "refresh-env-secret")
		require.NotContains(t, lossEv.Cause.Error(), "refresh-inline-secret")
		require.NotContains(t, lossEv.Cause.Error(), "crash-tok-7")
	})
}
