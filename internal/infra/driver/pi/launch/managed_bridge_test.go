//go:build !integration

package launch

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPinnedCoordinator verifies the embedded distribution's license and source provenance.
func TestPinnedCoordinator(t *testing.T) {
	t.Parallel()
	// Arrange the reviewed upstream revision.
	const revision = "325a180e73c3adabe46cdf4ae0528d96565d8103"

	// Act by separating the license notice from the module body.
	header, _, found := strings.Cut(coordinatorSource, "*/")

	// Assert the pinned license and source revision are present.
	require.True(t, found)
	require.Contains(t, header, "MIT License")
	require.Contains(t, header, "Copyright (c) 2026 Roman Nikulenkov")
	require.Contains(t, header, "Source git revision: "+revision+"\n")
}

// TestValidateProbeArgs checks operand-aware rejection of probe-unsafe Pi options.
func TestValidateProbeArgs(t *testing.T) {
	t.Parallel()
	// Arrange probe-unsafe options and safe provider/auth options including literal operands.
	rejected := []struct {
		name     string
		args     []string
		conflict string
	}{
		{name: "mode flag", args: []string{"--mode", "print"}, conflict: "--mode"},
		{name: "attached mode", args: []string{"--mode=json"}, conflict: "--mode"},
		{name: "session file", args: []string{"--session", "/tmp/s.jsonl"}, conflict: "--session"},
		{name: "session id", args: []string{"--session-id", "abc"}, conflict: "--session-id"},
		{name: "resume long", args: []string{"--resume"}, conflict: "--resume"},
		{name: "resume short", args: []string{"-r"}, conflict: "-r"},
		{name: "continue long", args: []string{"--continue"}, conflict: "--continue"},
		{name: "continue short", args: []string{"-c"}, conflict: "-c"},
		{name: "fork", args: []string{"--fork", "src.jsonl"}, conflict: "--fork"},
		{name: "export separate", args: []string{"--export", "out.html"}, conflict: "--export"},
		{name: "export attached", args: []string{"--export=out.html"}, conflict: "--export"},
		{name: "extension long", args: []string{"--extension", "ext.js"}, conflict: "--extension"},
		{name: "extension short", args: []string{"-e", "ext.js"}, conflict: "-e"},
		{name: "no mcp", args: []string{"--no-mcp"}, conflict: "--no-mcp"},
		{name: "no approve long", args: []string{"--no-approve"}, conflict: "--no-approve"},
		{name: "no approve short", args: []string{"-na"}, conflict: "-na"},
		{name: "end options", args: []string{"--", "prompt"}, conflict: "--"},
	}
	allowed := [][]string{
		nil,
		{"--provider", "anthropic", "--api-key", "sk-live"},
		{"--provider=openai", "--api-key=sk-attached"},
		{"--api-key", "--fork", "--name", "--resume", "--name", "--export"},
	}

	// Act and Assert unsafe flags fail while safe provider/auth flags and literal operands pass.
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateProbeArgs(tc.args)
			require.ErrorContains(t, err, tc.conflict)
		})
	}
	for _, args := range allowed {
		require.NoError(t, ValidateProbeArgs(args))
	}
}

// TestBuildProbeArgs checks bare RPC probe arguments normalize inline API keys and bind static models when needed.
func TestBuildProbeArgs(t *testing.T) {
	t.Parallel()
	// Arrange inline-key extra options with and without an explicit --model flag.
	cases := []struct {
		name  string
		extra []string
		model string
		want  []string
	}{
		{
			name:  "normalizes attached api-key and appends static model",
			extra: []string{"--provider", "anthropic", "--api-key=sk-1"},
			model: "anthropic/claude-sonnet-4",
			want: []string{
				"--mode", "rpc", "--no-session", "--no-extensions",
				"--model", "anthropic/claude-sonnet-4",
				"--provider", "anthropic", "--api-key", "sk-1",
			},
		},
		{
			name:  "does not duplicate model when extra_args already includes --model",
			extra: []string{"--model", "openai/gpt-5", "--api-key=sk-2"},
			model: "anthropic/claude-sonnet-4",
			want: []string{
				"--mode", "rpc", "--no-session", "--no-extensions",
				"--model", "openai/gpt-5", "--api-key", "sk-2",
			},
		},
		{
			name:  "appends static model when extra_args supplies --provider without --model",
			extra: []string{"--provider", "anthropic"},
			model: "claude-sonnet-4",
			want: []string{
				"--mode", "rpc", "--no-session", "--no-extensions",
				"--model", "claude-sonnet-4",
				"--provider", "anthropic",
			},
		},
		{
			name:  "omits static model without inline api-key and preserves literal operands",
			extra: []string{"--name", "--api-key=literal"},
			model: "anthropic/claude-sonnet-4",
			want: []string{
				"--mode", "rpc", "--no-session", "--no-extensions",
				"--name", "--api-key=literal",
			},
		},
	}

	// Act and Assert probe argv for each case.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, BuildProbeArgs(tc.extra, tc.model))
		})
	}
}

// TestInlineAPIKeyAndRestoreSelection checks both inline key forms and cold-resume selection stripping.
func TestInlineAPIKeyAndRestoreSelection(t *testing.T) {
	t.Parallel()
	// Arrange separate, attached, empty, and absent inline API key cases.
	separate := []string{
		"--provider", "anthropic", "--model", "claude-sonnet-4", "--thinking", "high", "--api-key", "sk-sep",
	}
	attached := []string{
		"--provider=anthropic", "--model=claude-sonnet-4", "--thinking=medium", "--api-key=sk-att",
	}
	empty := []string{
		"--provider", "anthropic", "--model", "claude-sonnet-4", "--thinking", "high", "--api-key=",
	}
	literal := []string{"--name", "--api-key", "--model", "openai/gpt-5", "--thinking", "low"}

	// Act and Assert inline detection and value extraction handle both forms accurately.
	require.True(t, HasInlineAPIKey(separate))
	require.Equal(t, []string{"sk-sep"}, InlineAPIKeyValues(separate))
	require.True(t, HasInlineAPIKey(attached))
	require.Equal(t, []string{"sk-att"}, InlineAPIKeyValues(attached))
	require.False(t, HasInlineAPIKey(empty))
	require.Empty(t, InlineAPIKeyValues(empty))
	require.False(t, HasInlineAPIKey(literal))
	require.Empty(t, InlineAPIKeyValues(literal))

	// Act and Assert restoreSelection preserves provider/model for both inline key forms and strips thinking.
	keptSep, restoreSep := restoreSelection(append([]string(nil), separate...))
	require.True(t, restoreSep)
	require.Equal(t, []string{"--provider", "anthropic", "--model", "claude-sonnet-4", "--api-key", "sk-sep"}, keptSep)

	keptAtt, restoreAtt := restoreSelection(append([]string(nil), attached...))
	require.True(t, restoreAtt)
	require.Equal(t, []string{"--provider=anthropic", "--model=claude-sonnet-4", "--api-key=sk-att"}, keptAtt)

	keptNoKey, restoreNoKey := restoreSelection(append([]string(nil), literal...))
	require.False(t, restoreNoKey)
	require.Equal(t, []string{"--name", "--api-key"}, keptNoKey)
}
