//go:build !integration

package pi

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

// TestResolveConfigDir verifies override, PI_CODING_AGENT_DIR fallback, and default ~/.pi/agent resolution.
func TestResolveConfigDir(t *testing.T) {
	t.Parallel()

	// Arrange store with an envConfigDir set.
	store := NewStore("/env/pi-agent")

	// Act & Assert explicit override wins over envConfigDir.
	dir, err := store.ResolveConfigDir("/explicit/pi-dir")
	require.NoError(t, err)
	require.Equal(t, "/explicit/pi-dir", dir)

	// Act & Assert envConfigDir wins over default home directory.
	dir, err = store.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, "/env/pi-agent", dir)

	// Act & Assert default resolves to ~/.pi/agent when both override and env are empty.
	defaultStore := NewStore("")
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	dir, err = defaultStore.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".pi", "agent"), dir)
}

// TestDecodeSettings verifies decoding of orchestrator.clients.pi settings into usecase Settings.
func TestDecodeSettings(t *testing.T) {
	t.Parallel()

	// Arrange store and valid JSON settings.
	store := NewStore("")

	// Act & Assert empty option returns zero defaults.
	settings, err := store.DecodeSettings(mo.None[[]byte]())
	require.NoError(t, err)
	require.True(t, settings.Tools.IsAbsent())
	require.True(t, settings.ExcludeTools.IsAbsent())
	require.False(t, settings.ReplaceSystemPrompt)

	// Act & Assert explicit empty tools slice is preserved as Some([]).
	settings, err = store.DecodeSettings(
		mo.Some([]byte(`{"tools":[],"exclude_tools":["bash"],"replace_system_prompt":true}`)),
	)
	require.NoError(t, err)
	tools, ok := settings.Tools.Get()
	require.True(t, ok)
	require.Empty(t, tools)
	excludeTools, ok := settings.ExcludeTools.Get()
	require.True(t, ok)
	require.Equal(t, []string{"bash"}, excludeTools)
	require.True(t, settings.ReplaceSystemPrompt)

	// Act & Assert malformed JSON returns error.
	_, err = store.DecodeSettings(mo.Some([]byte(`{bad`)))
	require.Error(t, err)
}

// TestRenderExtensionReservedFlags verifies all 42 Pi 1.10.0 built-in CLI flags are rejected.
func TestRenderExtensionReservedFlags(t *testing.T) {
	t.Parallel()

	// Arrange all 42 reserved Pi 1.10.0 built-in CLI long flags.
	reserved := []string{
		"agent-dir", "api-key", "append-system-prompt", "approve", "continue",
		"exclude-tools", "export", "extension", "fork", "help",
		"list-models", "mode", "model", "models", "name",
		"no-approve", "no-builtin-tools", "no-context-files", "no-extensions", "no-mcp",
		"no-prompt-templates", "no-session", "no-skills", "no-themes", "no-tools",
		"offline", "print", "prompt-template", "provider", "resume",
		"session", "session-dir", "session-id", "skill", "system-prompt",
		"theme", "thinking", "tools", "tui-mode", "use-theme",
		"verbose", "version",
	}
	require.Len(t, reserved, 42)
	require.Len(t, reservedCLIFlagList(), 42)

	store := NewStore("")
	for _, flag := range reserved {
		// Act: attempt to render extension with each reserved flag.
		_, err := store.RenderExtension(piuc.ExtensionSpec{
			HookArgs:            nil,
			BinaryPath:          "/usr/local/bin/subfleet",
			ClientName:          domainclient.Pi,
			FlagName:            flag,
			OwnershipMarker:     "// managed by subfleet setup; do not edit manually",
			Instructions:        "",
			ReplaceSystemPrompt: false,
			Tools:               mo.None[[]string](),
			ExcludeTools:        mo.None[[]string](),
		})

		// Assert reserved flag is rejected with clear --<flag> message.
		require.Error(t, err, "expected reserved flag %q to be rejected", flag)
		require.ErrorContains(t, err, "--"+flag)
	}
}

// TestRenderExtensionOutput verifies line-1 ownership marker, JSON config embedding, and special character escaping.
func TestRenderExtensionOutput(t *testing.T) {
	t.Parallel()

	// Arrange spec with special characters, quotes, backticks, newlines, and Unicode.
	store := NewStore("")
	spec := piuc.ExtensionSpec{
		HookArgs:            nil,
		BinaryPath:          `/opt/my "bin"/subfleet`,
		ClientName:          domainclient.Pi,
		FlagName:            "subfleet",
		OwnershipMarker:     "// managed by subfleet setup; do not edit manually",
		Instructions:        "Line 1\nLine 2 with `backticks`, \"quotes\", and \u2603",
		ReplaceSystemPrompt: true,
		Tools:               mo.Some([]string{"read", "mcp__subfleet__*"}),
		ExcludeTools:        mo.Some([]string{"bash"}),
	}

	// Act: render extension bytes.
	rendered, err := store.RenderExtension(spec)
	require.NoError(t, err)
	text := string(rendered)

	// Assert line 1 is the exact ownership marker.
	firstLine, _, found := strings.Cut(text, "\n")
	require.True(t, found)
	require.Equal(t, "// managed by subfleet setup; do not edit manually", firstLine)

	// Assert only node:child_process is imported.
	require.Contains(t, text, `import { spawn } from "node:child_process";`)

	// Assert embedded JSON config parses cleanly back to expected values.
	const prefix = "const CONFIG = "
	idx := strings.Index(text, prefix)
	require.Positive(t, idx)
	after := text[idx+len(prefix):]
	jsonLine, _, ok := strings.Cut(after, ";\n")
	require.True(t, ok)

	var cfg extensionConfigWire
	require.NoError(t, json.Unmarshal([]byte(jsonLine), &cfg))
	require.Equal(t, spec.BinaryPath, cfg.Binary)
	require.Equal(t, domainclient.Pi, cfg.ClientName)
	require.Equal(t, spec.FlagName, cfg.FlagName)
	require.Equal(t, spec.Instructions, cfg.Instructions)
	require.True(t, cfg.ReplaceSystemPrompt)
	require.True(t, cfg.HasTools)
	require.Equal(t, []string{"read", "mcp__subfleet__*"}, cfg.Tools)
	require.Equal(t, []string{"bash"}, cfg.ExcludeTools)

	// Assert deterministic rendering on repeated calls.
	rendered2, err := store.RenderExtension(spec)
	require.NoError(t, err)
	require.Equal(t, rendered, rendered2)
}
