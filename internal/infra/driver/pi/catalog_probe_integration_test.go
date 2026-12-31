//go:build integration

package pi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestPiProbeModelCatalog verifies side-effect-free catalog probing, mapping, validation, cancellation, and redaction.
func TestPiProbeModelCatalog(t *testing.T) {
	t.Parallel()
	// Arrange a fake Pi executable on a custom PATH directory.
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	require.NoError(t, os.MkdirAll(binDir, 0o750))
	argsLog := filepath.Join(dir, "args.json")
	envLog := filepath.Join(dir, "env.txt")
	modeFile := filepath.Join(dir, "mode")
	invokedMarker := filepath.Join(dir, "export-invoked")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf '1.7.0\n'
  exit 0
fi
mode="ok"
if [ -f "` + modeFile + `" ]; then
  mode=$(cat "` + modeFile + `")
fi
printf '%s\n' "$@" > "` + argsLog + `"
env | sort > "` + envLog + `"
# Enforce native Pi 1.12.0 CLI parsing: --api-key requires separate value tokens and --model binding.
has_key=false
has_model=false
prev=""
for arg in "$@"; do
  if [ "$prev" = "--api-key" ]; then
    [ -n "$arg" ] && has_key=true
    prev=""
    continue
  fi
  if [ "$prev" = "--model" ]; then
    [ -n "$arg" ] && has_model=true
    prev=""
    continue
  fi
  case "$arg" in
    --export|--export=*)
      printf 'invoked\n' > "` + invokedMarker + `"
      exit 3
      ;;
    --api-key=*)
      printf 'unknown flag %s\n' "$arg" >&2
      exit 2
      ;;
    --api-key) prev="--api-key" ;;
    --model) prev="--model" ;;
    --model=*) has_model=true ;;
  esac
done
if [ "$has_key" = true ] && [ "$has_model" = false ]; then
  printf -- '--api-key requires --model\n' >&2
  exit 2
fi
if [ "$mode" = "hang" ]; then
  sleep 30
  exit 0
fi
if [ "$mode" = "exit-secret" ]; then
  printf 'gateway rejected env-api-secret inline-key-1 inline-key-2 Authorization: Bearer hdr-tok-9\n' >&2
  exit 2
fi
IFS= read -r line || exit 1
id=$(printf '%s\n' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
case "$mode" in
  rpc-error)
    printf '{"type":"response","id":"%s","command":"get_available_models",' "$id"
    printf '"success":false,"error":"denied for env-api-secret and inline-key-1"}\n'
    ;;
  malformed)
    printf '{"type":"response","id":"%s","command":"get_available_models",' "$id"
    printf '"success":true,"data":"not-an-object"}\n'
    ;;
  empty)
    printf '{"type":"response","id":"%s","command":"get_available_models","success":true,"data":{"models":[]}}\n' "$id"
    ;;
  *)
    printf '{"type":"response","id":"%s","command":"get_available_models","success":true,"data":{"models":[' "$id"
    printf '{"provider":"anthropic","id":"claude-sonnet-4","input":["text","image"],"reasoning":true,'
    printf '"thinkingLevelMap":{"minimal":null,"xhigh":true},'
    printf '"inputLimits":{"images":{"maxPerMessage":4,"maxPerRequest":12}}},'
    printf '{"provider":"openai","id":"gpt-5-mini","input":["text"],"reasoning":false},'
    printf '{"provider":"local","id":"bare-model","input":["text","image"],"reasoning":true,'
    printf '"thinkingLevelMap":{"off":null,"minimal":null,"low":null,"medium":null,"high":null}}'
    printf ']}}\n'
    ;;
esac
`
	require.NoError(t, testfs.WriteExecutable(filepath.Join(binDir, "pi-probe"), []byte(script)))
	svc := New()
	baseSettings := executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "pi",
			Model:          "anthropic/claude-sonnet-4",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: config.Backend{
			Driver:    driver.PiRPC,
			Profile:   "",
			Bin:       "pi-probe",
			ExtraArgs: []string{"--provider", "anthropic", "--api-key", "inline-key-1", "--api-key=inline-key-2"},
			Env: map[string]string{
				"PATH":              binDir + ":" + os.Getenv("PATH"),
				"ANTHROPIC_API_KEY": "env-api-secret",
			},
			Settings: []byte("{}"),
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}

	// Assert capability support flags on Service.
	require.True(t, svc.SupportsCatalogProbe(baseSettings))
	require.True(t, svc.SupportsLiveRefresh(baseSettings.Backend))

	// Act by probing the fake Pi catalog.
	snap, err := svc.ProbeModelCatalog(t.Context(), baseSettings)

	// Assert mapped models, thinking tiers, image limits, ImageKnown, bare argv, and absence of Subfleet env.
	require.NoError(t, err)
	require.True(t, snap.ImageKnown)
	require.Equal(t, []chat.Model{
		{
			Name:      "anthropic/claude-sonnet-4",
			Thinking:  []string{"off", "low", "medium", "high", "xhigh"},
			ModelOnly: false,
		},
		{
			Name:      "openai/gpt-5-mini",
			Thinking:  []string{"off"},
			ModelOnly: false,
		},
		{
			Name:      "local/bare-model",
			Thinking:  []string{},
			ModelOnly: true,
		},
	}, snap.Models)
	require.Equal(t, map[string]chat.ImageLimits{
		"anthropic/claude-sonnet-4": {
			Supported:     true,
			MaxPerMessage: mo.Some[int32](4),
			MaxPerRequest: mo.Some[int32](12),
		},
		"openai/gpt-5-mini": {
			Supported:     false,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		},
		"local/bare-model": {
			Supported:     true,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		},
	}, snap.Images)
	rawArgs, err := os.ReadFile(argsLog)
	require.NoError(t, err)
	gotArgs := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	require.Equal(t, []string{
		"--mode", "rpc", "--no-session", "--no-extensions",
		"--model", "anthropic/claude-sonnet-4",
		"--provider", "anthropic", "--api-key", "inline-key-1", "--api-key", "inline-key-2",
	}, gotArgs)
	rawEnv, err := os.ReadFile(envLog)
	require.NoError(t, err)
	require.NotContains(t, string(rawEnv), "SUBFLEET_SESSION_ID=")
	require.NotContains(t, string(rawEnv), "SUBFLEET_MANAGED_PROOF=")

	// Act and Assert probe-unsafe extra_args including --export fail before spawning.
	for _, badArgs := range [][]string{
		{"--extension", "bad.js"},
		{"--export", filepath.Join(dir, "out.html")},
		{"--export=" + filepath.Join(dir, "out.html")},
	} {
		unsafe := baseSettings
		unsafe.Backend.ExtraArgs = badArgs
		_, err = svc.ProbeModelCatalog(t.Context(), unsafe)
		require.ErrorContains(t, err, strings.Split(badArgs[0], "=")[0])
	}
	_, statErr := os.Stat(invokedMarker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act and Assert RPC error, malformed response, empty models, and stderr exit redact secrets.
	for _, tc := range []struct {
		mode       string
		wantSubstr string
	}{
		{mode: "rpc-error", wantSubstr: "denied"},
		{mode: "malformed", wantSubstr: "invalid Pi get_available_models acknowledgment"},
		{mode: "empty", wantSubstr: "no models"},
		{mode: "exit-secret", wantSubstr: "gateway rejected"},
	} {
		require.NoError(t, os.WriteFile(modeFile, []byte(tc.mode), 0o600))
		_, probeErr := svc.ProbeModelCatalog(t.Context(), baseSettings)
		require.Error(t, probeErr, tc.mode)
		require.ErrorContains(t, probeErr, tc.wantSubstr)
		for _, secret := range []string{"env-api-secret", "inline-key-1", "inline-key-2", "hdr-tok-9"} {
			require.NotContains(t, probeErr.Error(), secret)
		}
	}

	// Act and Assert cancellation terminates the probe promptly.
	require.NoError(t, os.WriteFile(modeFile, []byte("hang"), 0o600))
	cancelCtx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = svc.ProbeModelCatalog(cancelCtx, baseSettings)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 3*time.Second)
}
