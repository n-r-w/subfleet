//go:build !integration

package textgen

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
)

const (
	primaryDriver   driver.Kind = "primary-driver"
	secondaryDriver driver.Kind = "secondary-driver"
	checkedDriver   driver.Kind = "checked-driver"
	otherDriver     driver.Kind = "other-driver"
)

// checkedGenerator pairs a generated mock Generator with a generated mock EligibilityChecker.
type checkedGenerator struct {
	*MockGenerator
	*MockEligibilityChecker
}

func catalogBackend(
	name string, kind driver.Kind, available bool, diag mo.Option[string], failure error,
) CatalogBackend {
	return CatalogBackend{
		Name: name,
		Config: config.Backend{
			Driver:    kind,
			Profile:   "",
			Bin:       "/opt/bin/" + name,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		Available:  available,
		Diagnostic: diag,
		Failure:    failure,
	}
}

// TestSuggestionEpoch verifies backend selection and fixed driver preferences.
func TestSuggestionEpoch(t *testing.T) {
	t.Parallel()
	// Arrange an eligible catalog and isolated generator.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogReader(ctrl)
	backend := catalogBackend("primary", primaryDriver, true, mo.None[string](), nil)
	catalog.EXPECT().Backends(gomock.Any()).Return([]CatalogBackend{backend})
	gen := NewMockGenerator(ctrl)
	svc := New(catalog, []Registration{{Driver: primaryDriver, Generator: gen}})
	closed := 0
	gen.EXPECT().OpenShadow(gomock.Any(), Request{
		Backend:      backend.Config,
		Model:        mo.Some("tiny"),
		Thinking:     mo.Some("low"),
		SystemPrompt: "suggest",
		Prompt:       "",
	}).Return(Shadow{
		Generate: func(_ context.Context, input string) (string, error) { return input, nil },
		Close:    func() { closed++ },
	}, nil)
	req := suggestions.OpenRequest{
		Backend: "primary",
		Model:   "tiny",
		Effort:  "low",
		System:  "suggest",
	}
	// Act through the configured backend.
	session, err := svc.OpenSuggestion(t.Context(), req)
	// Assert ownership passes to the caller.
	require.NoError(t, err)
	require.NotNil(t, session.Generate)
	require.Zero(t, closed)
	session.Close()
	require.Equal(t, 1, closed)
}

// TestBackendsFiltersEligibilityAndOrdersByRankThenName verifies listing excludes unregistered or ineligible
// backends, classifies typed executable-lookup failures for display, and preserves external diagnostics verbatim.
func TestBackendsFiltersEligibilityAndOrdersByRankThenName(t *testing.T) {
	t.Parallel()

	// Arrange a catalog with available, missing, denied, version-rejected, and eligibility-rejected backends.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogReader(ctrl)
	primaryGen := NewMockGenerator(ctrl)
	checked := checkedGenerator{
		MockGenerator:          NewMockGenerator(ctrl),
		MockEligibilityChecker: NewMockEligibilityChecker(ctrl),
	}
	missingErr := fmt.Errorf("arbitrary wrapper: %w", os.ErrNotExist)
	notFoundErr := fmt.Errorf("custom path lookup: %w", exec.ErrNotFound)
	deniedErr := fmt.Errorf("cannot exec binary: %w", os.ErrPermission)
	versionDiag := mo.Some("unsupported CLI version 0.1.0")
	ineligibleCfg := catalogBackend("bad-checked", checkedDriver, true, mo.None[string](), nil)
	eligibleChecked := catalogBackend("good-checked", checkedDriver, true, mo.None[string](), nil)
	catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
		eligibleChecked,
		catalogBackend("terminal", otherDriver, true, mo.None[string](), nil),
		catalogBackend("z-version", primaryDriver, false, versionDiag, errors.New("unsupported CLI version 0.1.0")),
		catalogBackend("m-missing", primaryDriver, false, mo.Some(missingErr.Error()), missingErr),
		catalogBackend("n-notfound", primaryDriver, false, mo.Some(notFoundErr.Error()), notFoundErr),
		catalogBackend("p-denied", primaryDriver, false, mo.Some(deniedErr.Error()), deniedErr),
		ineligibleCfg,
		catalogBackend("a-primary", primaryDriver, true, mo.None[string](), nil),
	})
	checked.MockEligibilityChecker.EXPECT().CheckTextGen(eligibleChecked.Config).Return(nil)
	checked.MockEligibilityChecker.EXPECT().
		CheckTextGen(ineligibleCfg.Config).
		Return(errors.New("conflicting --agent flag"))

	svc := New(catalog, []Registration{
		{Driver: primaryDriver, Generator: primaryGen},
		{Driver: checkedDriver, Generator: checked},
	})

	// Act by listing eligible configured backends.
	got := svc.Backends(t.Context())

	// Assert backends are filtered, ordered by rank then name, and expose both raw and display diagnostics.
	assert.Equal(t, []domaintextgen.Backend{
		{
			Name:              "a-primary",
			Available:         true,
			Diagnostic:        mo.None[string](),
			DisplayDiagnostic: mo.None[string](),
		},
		{
			Name:              "m-missing",
			Available:         false,
			Diagnostic:        mo.Some(missingErr.Error()),
			DisplayDiagnostic: mo.Some("Executable not found: /opt/bin/m-missing"),
		},
		{
			Name:              "n-notfound",
			Available:         false,
			Diagnostic:        mo.Some(notFoundErr.Error()),
			DisplayDiagnostic: mo.Some("Executable not found: /opt/bin/n-notfound"),
		},
		{
			Name:              "p-denied",
			Available:         false,
			Diagnostic:        mo.Some(deniedErr.Error()),
			DisplayDiagnostic: mo.Some("Executable not permitted: /opt/bin/p-denied"),
		},
		{
			Name:              "z-version",
			Available:         false,
			Diagnostic:        versionDiag,
			DisplayDiagnostic: versionDiag,
		},
		{
			Name:              "good-checked",
			Available:         true,
			Diagnostic:        mo.None[string](),
			DisplayDiagnostic: mo.None[string](),
		},
	}, got)
}

// TestValidateBackendChecksConfigurationWithoutAvailabilityProbes verifies ValidateBackend checks the active
// configuration snapshot and optional eligibility without invoking live availability probes.
func TestValidateBackendChecksConfigurationWithoutAvailabilityProbes(t *testing.T) {
	t.Parallel()

	const field = "backend"
	cases := []struct {
		name        string
		backend     string
		found       bool
		cfg         config.Backend
		checkErr    error
		expectCheck bool
		wantInvalid bool
	}{
		{
			name:        "empty auto skips lookup",
			backend:     "",
			found:       false,
			cfg:         config.Backend{},
			checkErr:    nil,
			expectCheck: false,
			wantInvalid: false,
		},
		{
			name:    "configured registered driver passes without live availability",
			backend: "offline-or-ready",
			found:   true,
			cfg: config.Backend{
				Driver:    primaryDriver,
				Profile:   "",
				Bin:       "pi",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			checkErr:    nil,
			expectCheck: false,
			wantInvalid: false,
		},
		{
			name:    "unregistered driver rejected",
			backend: "terminal",
			found:   true,
			cfg: config.Backend{
				Driver:    otherDriver,
				Profile:   "",
				Bin:       "term",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			checkErr:    nil,
			expectCheck: false,
			wantInvalid: true,
		},
		{
			name:    "eligibility rejected",
			backend: "rejected",
			found:   true,
			cfg: config.Backend{
				Driver:    checkedDriver,
				Profile:   "",
				Bin:       "agy",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			checkErr:    errors.New("conflicting flag"),
			expectCheck: true,
			wantInvalid: true,
		},
		{
			name:    "eligibility accepted",
			backend: "accepted",
			found:   true,
			cfg: config.Backend{
				Driver:    checkedDriver,
				Profile:   "",
				Bin:       "agy",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			checkErr:    nil,
			expectCheck: true,
			wantInvalid: false,
		},
		{
			name:        "unknown backend rejected",
			backend:     "missing",
			found:       false,
			cfg:         config.Backend{},
			checkErr:    nil,
			expectCheck: false,
			wantInvalid: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange config-only lookup expectations and zero live Backends probe calls.
			ctrl := gomock.NewController(t)
			catalog := NewMockCatalogReader(ctrl)
			primaryGen := NewMockGenerator(ctrl)
			checked := checkedGenerator{
				MockGenerator:          NewMockGenerator(ctrl),
				MockEligibilityChecker: NewMockEligibilityChecker(ctrl),
			}
			if tc.backend != "" {
				catalog.EXPECT().LookupBackend(tc.backend).Return(tc.cfg, tc.found)
			}
			if tc.expectCheck {
				checked.MockEligibilityChecker.EXPECT().CheckTextGen(tc.cfg).Return(tc.checkErr)
			}

			svc := New(catalog, []Registration{
				{Driver: primaryDriver, Generator: primaryGen},
				{Driver: checkedDriver, Generator: checked},
			})
			validate := svc.ValidateBackend(field)

			// Act by validating the effective backend setting once.
			errs := validate(t.Context(), settings.ScopeGlobal, map[string]settings.Value{
				field: settings.StringValue(tc.backend),
			}, nil)

			// Assert validation matches eligibility without calling live availability checks.
			if tc.wantInvalid {
				require.Len(t, errs, 1)
				assert.Equal(t, field, errs[0].Field)
			} else {
				assert.Empty(t, errs)
			}
		})
	}
}

// TestGenerateSelectionAndAttribution verifies Auto and explicit selection, eligibility gating,
// caller context forwarding, and selected backend attribution on both success and failure.
func TestGenerateSelectionAndAttribution(t *testing.T) {
	t.Parallel()

	providerErr := &domaintextgen.CommandError{
		Cause:      errors.New("exit status 1"),
		Diagnostic: "",
		Stderr:     "provider quota exceeded",
	}

	cases := []struct {
		name           string
		prompt         domaintextgen.Prompt
		wantBackend    string
		wantText       string
		wantErr        error
		wantDiagnostic string
		runGen         bool
		genText        string
		genErr         error
	}{
		{
			name: "auto selects first available eligible backend in priority order",
			prompt: domaintextgen.Prompt{
				Backend:      "",
				Model:        mo.Some("fast-model"),
				Thinking:     mo.Some("low"),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "a-secondary",
			wantText:       "generated",
			wantErr:        nil,
			wantDiagnostic: "",
			runGen:         true,
			genText:        "generated",
			genErr:         nil,
		},
		{
			name: "explicit selects requested eligible backend regardless of rank",
			prompt: domaintextgen.Prompt{
				Backend:      "good-checked",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "good-checked",
			wantText:       "checked-out",
			wantErr:        nil,
			wantDiagnostic: "",
			runGen:         true,
			genText:        "checked-out",
			genErr:         nil,
		},
		{
			name: "auto preserves selected backend attribution when generator fails",
			prompt: domaintextgen.Prompt{
				Backend:      "",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "a-secondary",
			wantText:       "",
			wantErr:        providerErr,
			wantDiagnostic: "",
			runGen:         true,
			genText:        "",
			genErr:         providerErr,
		},
		{
			name: "explicit unavailable returns ErrNoBackend with structured diagnostic",
			prompt: domaintextgen.Prompt{
				Backend:      "offline-primary",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "offline-primary",
			wantText:       "",
			wantErr:        domaintextgen.ErrNoBackend,
			wantDiagnostic: `text generation backend "offline-primary" is unavailable`,
			runGen:         false,
			genText:        "",
			genErr:         nil,
		},
		{
			name: "explicit ineligible returns ErrNoBackend with structured diagnostic",
			prompt: domaintextgen.Prompt{
				Backend:      "bad-checked",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "bad-checked",
			wantText:       "",
			wantErr:        domaintextgen.ErrNoBackend,
			wantDiagnostic: `backend "bad-checked" is not configured for text generation`,
			runGen:         false,
			genText:        "",
			genErr:         nil,
		},
		{
			name: "explicit missing returns ErrNoBackend with structured diagnostic",
			prompt: domaintextgen.Prompt{
				Backend:      "nonexistent",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend:    "nonexistent",
			wantText:       "",
			wantErr:        domaintextgen.ErrNoBackend,
			wantDiagnostic: `backend "nonexistent" is not configured for text generation`,
			runGen:         false,
			genText:        "",
			genErr:         nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange catalog backends spanning unavailable primary, available secondary, and checked drivers.
			ctrl := gomock.NewController(t)
			catalog := NewMockCatalogReader(ctrl)
			primaryGen := NewMockGenerator(ctrl)
			secondaryGen := NewMockGenerator(ctrl)
			checked := checkedGenerator{
				MockGenerator:          NewMockGenerator(ctrl),
				MockEligibilityChecker: NewMockEligibilityChecker(ctrl),
			}
			offlinePrimary := catalogBackend("offline-primary", primaryDriver, false, mo.Some("not installed"), nil)
			aSecondary := catalogBackend("a-secondary", secondaryDriver, true, mo.None[string](), nil)
			zSecondary := catalogBackend("z-secondary", secondaryDriver, true, mo.None[string](), nil)
			badChecked := catalogBackend("bad-checked", checkedDriver, true, mo.None[string](), nil)
			goodChecked := catalogBackend("good-checked", checkedDriver, true, mo.None[string](), nil)
			other := catalogBackend("terminal", otherDriver, true, mo.None[string](), nil)

			ctx := t.Context()
			catalog.EXPECT().Backends(ctx).Return([]CatalogBackend{
				other, zSecondary, badChecked, offlinePrimary, aSecondary, goodChecked,
			})
			checked.MockEligibilityChecker.EXPECT().CheckTextGen(badChecked.Config).Return(errors.New("ineligible"))
			checked.MockEligibilityChecker.EXPECT().CheckTextGen(goodChecked.Config).Return(nil)

			if tc.runGen {
				var target *MockGenerator
				var wantCfg config.Backend
				switch tc.wantBackend {
				case "a-secondary":
					target, wantCfg = secondaryGen, aSecondary.Config
				case "good-checked":
					target, wantCfg = checked.MockGenerator, goodChecked.Config
				}
				target.EXPECT().GenerateText(ctx, Request{
					Backend:      wantCfg,
					Model:        tc.prompt.Model,
					Thinking:     tc.prompt.Thinking,
					SystemPrompt: tc.prompt.SystemPrompt,
					Prompt:       tc.prompt.Input,
				}).DoAndReturn(func(genCtx context.Context, _ Request) (string, error) {
					assert.Equal(t, ctx, genCtx)
					return tc.genText, tc.genErr
				})
			}

			svc := New(catalog, []Registration{
				{Driver: primaryDriver, Generator: primaryGen},
				{Driver: secondaryDriver, Generator: secondaryGen},
				{Driver: checkedDriver, Generator: checked},
			})

			// Act by running one-shot generation.
			got, err := svc.Generate(ctx, tc.prompt)

			// Assert completion text, selected backend attribution, and error classification.
			assert.Equal(t, tc.wantBackend, got.Backend)
			assert.Equal(t, tc.wantText, got.Text)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				if tc.wantDiagnostic != "" {
					cmdErr, ok := errors.AsType[*domaintextgen.CommandError](err)
					require.True(t, ok)
					assert.Equal(t, tc.wantDiagnostic, cmdErr.Diagnostic)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// TestGenerateAutoNoAvailableBackend returns ErrNoBackend with an empty selected backend name.
func TestGenerateAutoNoAvailableBackend(t *testing.T) {
	t.Parallel()

	// Arrange a catalog where no eligible backend is available.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogReader(ctrl)
	primaryGen := NewMockGenerator(ctrl)
	catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
		catalogBackend("offline", primaryDriver, false, mo.Some("missing"), nil),
		catalogBackend("terminal", otherDriver, true, mo.None[string](), nil),
	})
	svc := New(catalog, []Registration{{Driver: primaryDriver, Generator: primaryGen}})

	// Act by generating with automatic backend selection.
	got, err := svc.Generate(t.Context(), domaintextgen.Prompt{
		Backend:      "",
		Model:        mo.None[string](),
		Thinking:     mo.None[string](),
		SystemPrompt: "sys",
		Input:        "input",
	})

	// Assert bare ErrNoBackend is returned with no backend selected.
	require.ErrorIs(t, err, domaintextgen.ErrNoBackend)
	_, hasCmdErr := errors.AsType[*domaintextgen.CommandError](err)
	assert.False(t, hasCmdErr)
	assert.Empty(t, got.Backend)
	assert.Empty(t, got.Text)
}
