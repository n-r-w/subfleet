//go:build integration

package quota

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Antigravity stub mode names, file names, and diagnostic error text.
const (
	// ModeHealthy returns the multi-group weekly-first quota snapshot.
	ModeHealthy = "healthy"
	// ModeRecovered returns an updated healthy snapshot to distinguish recovery from stale cache.
	ModeRecovered = "recovered"
	// ModeFail emits a diagnostic error on stderr and exits non-zero.
	ModeFail = "fail"
	// ModeGate records gate entry and waits on a FIFO before serving the post-gate mode.
	ModeGate = "gate"

	agyVersionLine     = "antigravity CLI version: 1.6.6"
	agyHealthyFile     = "agy-healthy.json"
	agyRecoveredFile   = "agy-recovered.json"
	agyModeFile        = "agy.mode"
	agyAfterGateFile   = "agy.after-gate"
	agyInvocationsFile = "agy.invocations"
	agyEnteredFile     = "agy.entered"
	agyGateFIFO        = "agy.fifo"
	agyFailStderr      = "antigravity usage probe failed: " +
		"upstream quota endpoint timed out after 15s (request_id=agy-timeout-42)"
)

// agyHealthyJSON carries weekly before 5h across two model groups, with the second group unused and reset-free.
const agyHealthyJSON = `{
  "command": {
    "data": {
      "groups": [
        {
          "name": "Gemini Models",
          "description": "Gemini 3 Pro, Gemini 3 Flash",
          "buckets": [
            {
              "id": "gemini-weekly",
              "name": "Weekly",
              "window": "weekly",
              "remaining_fraction": 0.77,
              "reset_time": "2026-12-31T20:00:00Z"
            },
            {
              "id": "gemini-5h",
              "name": "5h",
              "window": "5h",
              "remaining_fraction": 0.87,
              "reset_time": "2026-12-31T08:00:00Z"
            }
          ]
        },
        {
          "name": "Claude and GPT models",
          "description": "Claude Sonnet 4.6, GPT-5.4",
          "buckets": [
            {
              "id": "claude-weekly",
              "name": "Weekly",
              "window": "weekly",
              "remaining_fraction": 1.0,
              "reset_time": ""
            },
            {
              "id": "claude-5h",
              "name": "5h",
              "window": "5h",
              "remaining_fraction": 1.0,
              "reset_time": ""
            }
          ]
        }
      ]
    }
  }
}
`

// agyRecoveredJSON returns higher remaining shares after a failed probe recovers.
const agyRecoveredJSON = `{
  "command": {
    "data": {
      "groups": [
        {
          "name": "Gemini Models",
          "description": "Gemini 3 Pro, Gemini 3 Flash",
          "buckets": [
            {
              "id": "gemini-weekly",
              "name": "Weekly",
              "window": "weekly",
              "remaining_fraction": 0.81,
              "reset_time": "2026-12-31T20:00:00Z"
            },
            {
              "id": "gemini-5h",
              "name": "5h",
              "window": "5h",
              "remaining_fraction": 0.92,
              "reset_time": "2026-12-31T08:00:00Z"
            }
          ]
        },
        {
          "name": "Claude and GPT models",
          "description": "Claude Sonnet 4.6, GPT-5.4",
          "buckets": [
            {
              "id": "claude-weekly",
              "name": "Weekly",
              "window": "weekly",
              "remaining_fraction": 1.0,
              "reset_time": ""
            },
            {
              "id": "claude-5h",
              "name": "5h",
              "window": "5h",
              "remaining_fraction": 1.0,
              "reset_time": ""
            }
          ]
        }
      ]
    }
  }
}
`

// shellQuote wraps value in POSIX single quotes, escaping embedded single quotes.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// buildAgyStubScript builds the fast POSIX shell executable for controlled agy usage probes.
func buildAgyStubScript(stateDir string) []byte {
	const script = `#!/bin/sh
set -eu
if [ "$#" -ge 1 ] && [ "$1" = "--version" ]; then
  printf '%%s\n' %s
  exit 0
fi
if [ "$#" -ge 2 ] && [ "$1" = "--gemini-dir" ]; then
  shift 2
fi
if [ "$#" -ne 2 ] || [ "$1" != "usage" ] || [ "$2" != "--json" ]; then
  printf 'unexpected agy arguments: %%s\n' "$*" >&2
  exit 2
fi
printf '1\n' >> %s
mode="$(cat %s)"
if [ "$mode" = "gate" ]; then
  printf '1\n' >> %s
  IFS= read -r _ < %s || true
  mode="$(cat %s)"
fi
case "$mode" in
  healthy)
    exec cat %s
    ;;
  recovered)
    exec cat %s
    ;;
  fail)
    printf '%%s\n' %s >&2
    exit 1
    ;;
  *)
    printf 'unknown agy stub mode: %%s\n' "$mode" >&2
    exit 3
    ;;
esac
`
	return fmt.Appendf(
		nil,
		script,
		shellQuote(agyVersionLine),
		shellQuote(filepath.Join(stateDir, agyInvocationsFile)),
		shellQuote(filepath.Join(stateDir, agyModeFile)),
		shellQuote(filepath.Join(stateDir, agyEnteredFile)),
		shellQuote(filepath.Join(stateDir, agyGateFIFO)),
		shellQuote(filepath.Join(stateDir, agyAfterGateFile)),
		shellQuote(filepath.Join(stateDir, agyHealthyFile)),
		shellQuote(filepath.Join(stateDir, agyRecoveredFile)),
		shellQuote(agyFailStderr),
	)
}
