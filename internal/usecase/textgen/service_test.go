//go:build !integration

package textgen

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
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

func catalogBackend(name string, kind driver.Kind, available bool, diag mo.Option[string]) CatalogBackend {
	return CatalogBackend{
		Name: name,
		Config: config.Backend{
			Driver:    kind,
			Profile:   "",
			Bin:       name,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		Available:  available,
		Diagnostic: diag,
	}
}

// TestBackendsFiltersEligibilityAndOrdersByRankThenName verifies listing excludes unregistered or ineligible
// backends while preserving unavailable eligible installations and their diagnostics in priority order.
func TestBackendsFiltersEligibilityAndOrdersByRankThenName(t *testing.T) {
	t.Parallel()

	// Arrange a catalog containing multiple drivers, an unavailable backend, and an eligibility-rejected backend.
	ctrl := gomock.NewController(t)
	catalog := NewMockCatalogReader(ctrl)
	primaryGen := NewMockGenerator(ctrl)
	checked := checkedGenerator{
		MockGenerator:          NewMockGenerator(ctrl),
		MockEligibilityChecker: NewMockEligibilityChecker(ctrl),
	}
	unavailableDiag := mo.Some("binary not found")
	ineligibleCfg := catalogBackend("bad-checked", checkedDriver, true, mo.None[string]())
	eligibleChecked := catalogBackend("good-checked", checkedDriver, true, mo.None[string]())
	catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
		eligibleChecked,
		catalogBackend("terminal", otherDriver, true, mo.None[string]()),
		catalogBackend("z-primary", primaryDriver, false, unavailableDiag),
		ineligibleCfg,
		catalogBackend("a-primary", primaryDriver, true, mo.None[string]()),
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

	// Assert backends are filtered and ordered by registration rank then alphabetically by name.
	assert.Equal(t, []domaintextgen.Backend{
		{Name: "a-primary", Available: true, Diagnostic: mo.None[string]()},
		{Name: "z-primary", Available: false, Diagnostic: unavailableDiag},
		{Name: "good-checked", Available: true, Diagnostic: mo.None[string]()},
	}, got)
}

// TestIsConfiguredAndValidateBackend enforces the same eligibility decision without requiring live availability.
func TestIsConfiguredAndValidateBackend(t *testing.T) {
	t.Parallel()

	const field = "backend"
	cases := []struct {
		name           string
		backend        string
		wantConfigured bool
		wantInvalid    bool
	}{
		{name: "empty auto", backend: "", wantConfigured: false, wantInvalid: false},
		{name: "eligible available", backend: "ready", wantConfigured: true, wantInvalid: false},
		{name: "eligible unavailable", backend: "offline", wantConfigured: true, wantInvalid: false},
		{name: "unregistered driver", backend: "terminal", wantConfigured: false, wantInvalid: true},
		{name: "eligibility rejected", backend: "rejected", wantConfigured: false, wantInvalid: true},
		{name: "unknown backend", backend: "missing", wantConfigured: false, wantInvalid: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange catalog entries covering available, unavailable, unregistered, and eligibility-rejected backends.
			ctrl := gomock.NewController(t)
			catalog := NewMockCatalogReader(ctrl)
			primaryGen := NewMockGenerator(ctrl)
			checked := checkedGenerator{
				MockGenerator:          NewMockGenerator(ctrl),
				MockEligibilityChecker: NewMockEligibilityChecker(ctrl),
			}
			ready := catalogBackend("ready", primaryDriver, true, mo.None[string]())
			offline := catalogBackend("offline", primaryDriver, false, mo.Some("missing"))
			rejected := catalogBackend("rejected", checkedDriver, true, mo.None[string]())
			terminal := catalogBackend("terminal", otherDriver, true, mo.None[string]())

			if tc.backend != "" {
				catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
					ready, offline, rejected, terminal,
				}).Times(2)
				checked.MockEligibilityChecker.EXPECT().CheckTextGen(rejected.Config).
					Return(errors.New("conflicting flag")).Times(2)
			}

			svc := New(catalog, []Registration{
				{Driver: primaryDriver, Generator: primaryGen},
				{Driver: checkedDriver, Generator: checked},
			})
			validate := svc.ValidateBackend(field)

			// Act by checking IsConfigured and validating the effective backend setting.
			configured := svc.IsConfigured(t.Context(), tc.backend)
			errs := validate(t.Context(), settings.ScopeGlobal, map[string]settings.Value{
				field: settings.StringValue(tc.backend),
			}, nil)

			// Assert configuration eligibility and field validation agree.
			assert.Equal(t, tc.wantConfigured, configured)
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
		name        string
		prompt      domaintextgen.Prompt
		wantBackend string
		wantText    string
		wantErr     error
		runGen      bool
		genText     string
		genErr      error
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
			wantBackend: "a-secondary",
			wantText:    "generated",
			wantErr:     nil,
			runGen:      true,
			genText:     "generated",
			genErr:      nil,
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
			wantBackend: "good-checked",
			wantText:    "checked-out",
			wantErr:     nil,
			runGen:      true,
			genText:     "checked-out",
			genErr:      nil,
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
			wantBackend: "a-secondary",
			wantText:    "",
			wantErr:     providerErr,
			runGen:      true,
			genText:     "",
			genErr:      providerErr,
		},
		{
			name: "explicit unavailable returns ErrNoBackend with explicit backend name",
			prompt: domaintextgen.Prompt{
				Backend:      "offline-primary",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend: "offline-primary",
			wantText:    "",
			wantErr:     domaintextgen.ErrNoBackend,
			runGen:      false,
			genText:     "",
			genErr:      nil,
		},
		{
			name: "explicit ineligible returns ErrNoBackend with explicit backend name",
			prompt: domaintextgen.Prompt{
				Backend:      "bad-checked",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend: "bad-checked",
			wantText:    "",
			wantErr:     domaintextgen.ErrNoBackend,
			runGen:      false,
			genText:     "",
			genErr:      nil,
		},
		{
			name: "explicit missing returns ErrNoBackend with explicit backend name",
			prompt: domaintextgen.Prompt{
				Backend:      "nonexistent",
				Model:        mo.None[string](),
				Thinking:     mo.None[string](),
				SystemPrompt: "sys",
				Input:        "hello",
			},
			wantBackend: "nonexistent",
			wantText:    "",
			wantErr:     domaintextgen.ErrNoBackend,
			runGen:      false,
			genText:     "",
			genErr:      nil,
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
			offlinePrimary := catalogBackend("offline-primary", primaryDriver, false, mo.Some("not installed"))
			aSecondary := catalogBackend("a-secondary", secondaryDriver, true, mo.None[string]())
			zSecondary := catalogBackend("z-secondary", secondaryDriver, true, mo.None[string]())
			badChecked := catalogBackend("bad-checked", checkedDriver, true, mo.None[string]())
			goodChecked := catalogBackend("good-checked", checkedDriver, true, mo.None[string]())
			other := catalogBackend("terminal", otherDriver, true, mo.None[string]())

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
		catalogBackend("offline", primaryDriver, false, mo.Some("missing")),
		catalogBackend("terminal", otherDriver, true, mo.None[string]()),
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

	// Assert ErrNoBackend is returned with no backend selected.
	require.ErrorIs(t, err, domaintextgen.ErrNoBackend)
	assert.Empty(t, got.Backend)
	assert.Empty(t, got.Text)
}
