//go:build !integration

package quota

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
)

// TestParseUsageNormalizesWeeklyFirstAndMapsMetadata verifies window ordering, metadata mapping, and fraction rounding.
func TestParseUsageNormalizesWeeklyFirstAndMapsMetadata(t *testing.T) {
	t.Parallel()

	// Arrange an Antigravity usage JSON payload with weekly listed before 5h, multi-group metadata,
	// an unknown window duration, and an optional reset timestamp.
	const payload = `{
		"command": {
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"description": "Gemini 2.5 Pro, Gemini 2.5 Flash",
						"buckets": [
							{
								"id": "gemini-wk",
								"name": "Weekly",
								"window": "weekly",
								"remaining_fraction": 0.754,
								"reset_time": "2026-04-27T00:00:00Z"
							},
							{
								"id": "gemini-5h",
								"name": "5h",
								"window": "5h",
								"remaining_fraction": 0.002,
								"reset_time": "2026-04-20T15:30:00+02:00"
							}
						]
					},
					{
						"name": "Claude and GPT models",
						"description": "   ",
						"buckets": [
							{
								"id": "other-custom",
								"name": "Monthly",
								"window": "monthly",
								"remaining_fraction": 1.0,
								"reset_time": ""
							},
							{
								"id": "other-5h",
								"name": "5h",
								"window": "5h",
								"remaining_fraction": 0.0
							}
						]
					}
				]
			}
		}
	}`
	observedAt := time.Date(2026, time.April, 20, 12, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))

	// Act by parsing the usage payload.
	snap, err := parseUsage([]byte(payload), observedAt)

	// Assert normalized group ordering, window durations, descriptions, percentages, and UTC timestamps.
	require.NoError(t, err)
	require.Equal(t, observedAt.UTC(), snap.UpdatedAt)
	require.True(t, snap.Plan.IsNone())
	require.True(t, snap.Credits.IsNone())
	require.Equal(t, []domainquota.Group{
		{
			ID:          "",
			Name:        "Gemini Models",
			Description: mo.Some("Gemini 2.5 Pro, Gemini 2.5 Flash"),
			Windows: []domainquota.Window{
				{
					Key:              "5h",
					Label:            "5h",
					Duration:         5 * time.Hour,
					RemainingPercent: 1,
					ResetAt:          mo.Some(time.Date(2026, time.April, 20, 13, 30, 0, 0, time.UTC)),
				},
				{
					Key:              "wk",
					Label:            "Weekly",
					Duration:         7 * 24 * time.Hour,
					RemainingPercent: 75,
					ResetAt:          mo.Some(time.Date(2026, time.April, 27, 0, 0, 0, 0, time.UTC)),
				},
			},
		},
		{
			ID:          "",
			Name:        "Claude and GPT models",
			Description: mo.None[string](),
			Windows: []domainquota.Window{
				{
					Key:              "5h",
					Label:            "5h",
					Duration:         5 * time.Hour,
					RemainingPercent: 0,
					ResetAt:          mo.None[time.Time](),
				},
				{
					Key:              "monthly",
					Label:            "monthly",
					Duration:         0,
					RemainingPercent: 100,
					ResetAt:          mo.None[time.Time](),
				},
			},
		},
	}, snap.Groups)
}

// TestParseUsageRejectsInvalidPayloads verifies malformed JSON, missing remaining_fraction, and bad reset_time fail.
func TestParseUsageRejectsInvalidPayloads(t *testing.T) {
	t.Parallel()

	// Arrange invalid Antigravity usage payloads covering syntax, schema, missing measurement, and timestamp errors.
	cases := []struct {
		name    string
		payload string
	}{
		{
			name:    "invalid JSON",
			payload: `{"command":`,
		},
		{
			name:    "missing command object",
			payload: `{}`,
		},
		{
			name:    "missing command data object",
			payload: `{"command":{}}`,
		},
		{
			name:    "missing remaining_fraction",
			payload: `{"command":{"data":{"groups":[{"name":"G","buckets":[{"window":"5h"}]}]}}}`,
		},
		{
			name:    "null remaining_fraction",
			payload: `{"command":{"data":{"groups":[{"name":"G","buckets":[{"window":"5h","remaining_fraction":null}]}]}}}`,
		},
		{
			name: "invalid RFC3339 reset_time",
			payload: `{"command":{"data":{"groups":[{"name":"G","buckets":[` +
				`{"window":"5h","remaining_fraction":0.5,"reset_time":"not-a-timestamp"}]}]}}}`,
		},
	}

	observedAt := time.Date(2026, time.April, 20, 12, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by parsing the malformed payload.
			_, err := parseUsage([]byte(tc.payload), observedAt)

			// Assert an explicit error is returned instead of fabricating zero values.
			require.Error(t, err)
		})
	}
}

// TestResolveLexicalIdentity verifies deterministic default and hashed IDs across env vars and --gemini-dir forms.
func TestResolveLexicalIdentity(t *testing.T) {
	// Arrange a clean daemon process environment with no Antigravity home overrides.
	t.Setenv("GEMINI_CLI_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	// Act by resolving default, explicit default .gemini, and unrelated-selector configurations.
	defaultDesc := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  nil,
	})
	explicitDefaultHyphen := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini-dir", ".gemini"},
	})
	explicitDefaultUnderscore := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini_dir=./.gemini/"},
	})
	unrelatedDesc := Resolve(Selectors{
		Executable: "/custom/agy",
		Env: map[string]string{
			"AGY_CLI_DISABLE_AUTO_UPDATE": "true",
			"OTHER_ENV":                   "value",
		},
		ExtraArgs: []string{"--add-dir", "/tmp", "--", "--gemini-dir", "/after-delimiter", "--gemini_dir", "/after"},
	})

	// Assert default, explicit default .gemini, and unrelated configs yield the canonical default descriptor.
	require.Equal(t, "antigravity:default", defaultDesc.SubscriptionID)
	require.Equal(t, "Antigravity", defaultDesc.ProviderLabel)
	require.Equal(t, "AGY", defaultDesc.ShortProviderLabel)
	require.Equal(t, defaultDesc, explicitDefaultHyphen)
	require.Equal(t, defaultDesc, explicitDefaultUnderscore)
	require.Equal(t, defaultDesc, unrelatedDesc)

	// Act by resolving --gemini-dir and --gemini_dir in separate, equals, spaced, trailing-slash, and repeated forms.
	dirSpace := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini-dir", "/tmp/my dir"},
	})
	dirEqualsClean := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini-dir=/tmp/my dir/"},
	})
	dirUnderscoreSpace := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini_dir", "/tmp/my dir"},
	})
	dirUnderscoreEquals := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini_dir=/tmp/my dir/"},
	})
	dirRepeated := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini_dir", "/tmp/ignored", "--gemini-dir=/tmp/my dir"},
	})
	dirResetToDefault := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  []string{"--gemini-dir", "/tmp/my dir", "--gemini_dir", ".gemini"},
	})

	// Assert equivalent directory selectors yield the exact same hashed ID with 12 hex characters.
	require.True(t, strings.HasPrefix(dirSpace.SubscriptionID, "antigravity:"))
	require.NotEqual(t, "antigravity:default", dirSpace.SubscriptionID)
	require.Len(t, strings.TrimPrefix(dirSpace.SubscriptionID, "antigravity:"), 12)
	require.Equal(t, dirSpace, dirEqualsClean)
	require.Equal(t, dirSpace, dirUnderscoreSpace)
	require.Equal(t, dirSpace, dirUnderscoreEquals)
	require.Equal(t, dirSpace, dirRepeated)
	require.Equal(t, defaultDesc, dirResetToDefault)

	// Act by resolving distinct env overrides.
	geminiHome := Resolve(Selectors{
		Executable: "agy",
		Env:        map[string]string{"GEMINI_CLI_HOME": "/tmp/gemini-home"},
		ExtraArgs:  nil,
	})
	xdgConfig := Resolve(Selectors{
		Executable: "agy",
		Env:        map[string]string{"XDG_CONFIG_HOME": "/tmp/xdg-config"},
		ExtraArgs:  nil,
	})
	xdgData := Resolve(Selectors{
		Executable: "agy",
		Env:        map[string]string{"XDG_DATA_HOME": "/tmp/xdg-data"},
		ExtraArgs:  nil,
	})

	// Assert each distinct selector produces a unique non-default subscription ID.
	ids := []string{
		defaultDesc.SubscriptionID,
		dirSpace.SubscriptionID,
		geminiHome.SubscriptionID,
		xdgConfig.SubscriptionID,
		xdgData.SubscriptionID,
	}
	require.Len(t, uniqueStrings(ids), len(ids))
}

// TestResolveMatchesDaemonEnvironment verifies explicit settings equal to daemon env resolve to antigravity:default.
func TestResolveMatchesDaemonEnvironment(t *testing.T) {
	// Arrange a daemon process environment with explicit Antigravity and XDG home variables.
	t.Setenv("GEMINI_CLI_HOME", "/daemon/gemini")
	t.Setenv("XDG_CONFIG_HOME", "/daemon/config")
	t.Setenv("XDG_DATA_HOME", "/daemon/data")

	// Act by resolving inherited, matching, cleared, and partially overridden environments.
	inherited := Resolve(Selectors{
		Executable: "agy",
		Env:        nil,
		ExtraArgs:  nil,
	})
	explicitSame := Resolve(Selectors{
		Executable: "agy",
		Env: map[string]string{
			"GEMINI_CLI_HOME": "/daemon/gemini/",
			"XDG_CONFIG_HOME": "/daemon/config",
			"XDG_DATA_HOME":   "/daemon/data/",
		},
		ExtraArgs: nil,
	})
	explicitCleared := Resolve(Selectors{
		Executable: "agy",
		Env:        map[string]string{"GEMINI_CLI_HOME": ""},
		ExtraArgs:  nil,
	})
	partialOverride := Resolve(Selectors{
		Executable: "agy",
		Env:        map[string]string{"GEMINI_CLI_HOME": "/other/gemini"},
		ExtraArgs:  nil,
	})
	partialOverrideWithSameXDG := Resolve(Selectors{
		Executable: "agy",
		Env: map[string]string{
			"GEMINI_CLI_HOME": "/other/gemini",
			"XDG_CONFIG_HOME": "/daemon/config/",
		},
		ExtraArgs: nil,
	})

	// Assert matching envs yield antigravity:default while cleared or overridden envs hash consistently.
	require.Equal(t, "antigravity:default", inherited.SubscriptionID)
	require.Equal(t, inherited, explicitSame)
	require.NotEqual(t, "antigravity:default", explicitCleared.SubscriptionID)
	require.NotEqual(t, "antigravity:default", partialOverride.SubscriptionID)
	require.NotEqual(t, explicitCleared.SubscriptionID, partialOverride.SubscriptionID)
	require.Equal(t, partialOverride, partialOverrideWithSameXDG)
}

// TestExtractGeminiDirAndUnsupportedOverride verifies both flag spellings, default equivalence, and probe rejection.
func TestExtractGeminiDirAndUnsupportedOverride(t *testing.T) {
	t.Parallel()

	// Act and assert default, repeated, mixed-spelling, explicit .gemini, reset, and delimiter-separated extra_args.
	require.Empty(t, extractGeminiDir(nil))
	require.Empty(t, extractGeminiDir([]string{"--add-dir", "/tmp"}))
	require.Empty(t, extractGeminiDir([]string{"--", "--gemini-dir", "/ignored", "--gemini_dir", "/ignored-2"}))
	require.Empty(t, extractGeminiDir([]string{"--gemini-dir", ".gemini"}))
	require.Empty(t, extractGeminiDir([]string{"--gemini_dir=./.gemini/"}))
	require.Empty(t, extractGeminiDir([]string{"--gemini-dir", "/first", "--gemini_dir="}))
	require.Empty(t, extractGeminiDir([]string{"--gemini_dir", "/first", "--gemini-dir", "./.gemini"}))
	require.Equal(t, "/tmp/dir b", extractGeminiDir([]string{
		"--gemini-dir", "/tmp/dir a",
		"--gemini_dir=/tmp/dir b/",
		"--gemini-dir", "--other-flag",
	}))
	require.Equal(t, "/tmp/dir c", extractGeminiDir([]string{
		"--gemini_dir", "/tmp/dir a",
		"--gemini-dir", "/tmp/dir c",
	}))

	// Act by probing non-default directory overrides for both flag spellings without an executable present.
	for _, args := range [][]string{
		{"--gemini-dir", "/tmp/custom-a"},
		{"--gemini_dir=/tmp/custom-b"},
	} {
		_, err := Probe(t.Context(), Selectors{
			Executable: "/nonexistent/agy",
			Env:        nil,
			ExtraArgs:  args,
		})

		// Assert an actionable unsupported-override error is returned instead of launching the CLI.
		require.Error(t, err)
		require.ErrorContains(t, err, "--gemini-dir")
		require.ErrorContains(t, err, "--gemini_dir")
		require.ErrorContains(t, err, "GEMINI_CLI_HOME")
		require.ErrorContains(t, err, "XDG_CONFIG_HOME")
		require.ErrorContains(t, err, "XDG_DATA_HOME")
	}
}

// TestFormatProbeErrorTranslatesRuntimeAndPreservesStderr verifies Antigravity user-facing error translation.
func TestFormatProbeErrorTranslatesRuntimeAndPreservesStderr(t *testing.T) {
	t.Parallel()

	// Arrange timeout, missing executable, OS permission error, non-zero stderr, and canceled errors.
	rawTimeout := errors.Join(errors.New("signal: killed"), context.DeadlineExceeded)
	missingErr := fmt.Errorf("look up agy: %w", exec.ErrNotFound)
	permErr := fmt.Errorf("start agy: %w", &os.PathError{
		Op:   "fork/exec",
		Path: "/restricted/agy",
		Err:  os.ErrPermission,
	})
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	// Act by formatting each failure mode.
	timeoutPlain := formatProbeError(t.Context(), rawTimeout, "", "agy", 20*time.Second)
	timeoutWithStderr := formatProbeError(t.Context(), rawTimeout, "  proxy stalled\n", "agy", 20*time.Second)
	missing := formatProbeError(t.Context(), missingErr, "", "/bad/agy", 20*time.Second)
	perm := formatProbeError(t.Context(), permErr, "", "/restricted/agy", 20*time.Second)
	withStderr := formatProbeError(t.Context(), errors.New("exit status 1"), "login required\n", "agy", 20*time.Second)
	canceled := formatProbeError(canceledCtx, errors.New("signal: killed"), "", "agy", 20*time.Second)

	// Assert Go runtime strings stay out of UI text while OS diagnostics, stderr, and causes remain intact.
	require.Equal(t, "Antigravity quota check timed out after 20s", timeoutPlain.Error())
	require.ErrorIs(t, timeoutPlain, context.DeadlineExceeded)
	require.Equal(t, "Antigravity quota check timed out after 20s\nproxy stalled", timeoutWithStderr.Error())
	require.ErrorIs(t, timeoutWithStderr, context.DeadlineExceeded)
	require.Equal(t, "Antigravity CLI executable \"/bad/agy\" was not found", missing.Error())
	require.ErrorIs(t, missing, exec.ErrNotFound)
	require.Equal(t, "fork/exec /restricted/agy: permission denied", perm.Error())
	require.ErrorIs(t, perm, os.ErrPermission)
	require.Equal(t, "login required", withStderr.Error())
	require.ErrorIs(t, canceled, context.Canceled)
}

func uniqueStrings(values []string) map[string]struct{} {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}
	return seen
}
