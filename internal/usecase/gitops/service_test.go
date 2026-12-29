//go:build !integration

package gitops

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
)

const (
	taskID                          = "task"
	root                            = "/checkout"
	canonicalRoot                   = "/physical/checkout"
	writerKind          driver.Kind = "writer-driver"
	secondaryWriterKind driver.Kind = "secondary-writer-driver"
	sourceBranch                    = "feature"
	targetBranch                    = "main"
	remote                          = "origin"
	targetRef                       = "refs/remotes/origin/main"
	sourceRef                       = "refs/heads/feature"
	publishedRef                    = "refs/remotes/origin/feature"
	remoteURL                       = "https://example.test/team/repo.git"
	indexHash                       = "reviewed-index"
)

type fixture struct {
	s        *Service
	auth     *MockCheckoutAuthorizer
	git      *MockGitExecutor
	reviews  *MockHostedReviewer
	gen      *MockTextGenerator
	settings *MockSettingsReader
	catalog  *MockCatalogReader
	live     *MockLiveNotifier
}

func setup(t *testing.T) fixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	auth, git := NewMockCheckoutAuthorizer(ctrl), NewMockGitExecutor(ctrl)
	reviews, gen := NewMockHostedReviewer(ctrl), NewMockTextGenerator(ctrl)
	prefs, catalog, live := NewMockSettingsReader(ctrl), NewMockCatalogReader(ctrl), NewMockLiveNotifier(ctrl)
	s := New(auth, git, reviews, []TextGeneratorRegistration{
		{Driver: writerKind, Generator: gen},
		{Driver: secondaryWriterKind, Generator: gen},
	}, prefs, catalog, live)
	return fixture{
		s:        s,
		auth:     auth,
		git:      git,
		reviews:  reviews,
		gen:      gen,
		settings: prefs,
		catalog:  catalog,
		live:     live,
	}
}

func checkoutBinding() AuthorizedCheckout {
	return AuthorizedCheckout{
		Root:            canonicalRoot,
		ProjectKey:      mo.Some("project"),
		WorktreeBaseRef: mo.Some(targetRef),
	}
}

// taskCheckout constructs a chat selection for direct Git operation tests.
func taskCheckout(task string, session mo.Option[string], expectedRoot string) web.GitCheckoutTarget {
	return web.GitCheckoutTarget{
		Review: web.ReviewTarget{
			Kind:       web.TargetKindTask,
			TaskID:     task,
			SessionID:  session,
			ProjectKey: "",
			WorktreeID: mo.None[string](),
		},
		Root: expectedRoot,
	}
}

// taskAuthorization builds the corresponding expectation at the authorization port.
func taskAuthorization(task string, session mo.Option[string], expectedRoot string) CheckoutAuthTarget {
	return CheckoutAuthTarget{
		TaskID:       mo.Some(task),
		SessionID:    session,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		ExpectedRoot: expectedRoot,
	}
}

// expectAuthorization admits the default chat checkout.
func expectAuthorization(t *testing.T, f fixture) *gomock.Call {
	t.Helper()
	return f.auth.EXPECT().AuthorizeCheckout(t.Context(), taskAuthorization(taskID, mo.None[string](), root)).
		Return(checkoutBinding(), nil)
}

func checkoutState() gitops.CheckoutState {
	return gitops.CheckoutState{
		HeadOID:         "local-tip",
		Branch:          mo.Some(sourceBranch),
		Detached:        false,
		Unborn:          false,
		IndexHash:       indexHash,
		Upstream:        mo.Some("origin/feature"),
		UpstreamRemote:  mo.Some(remote),
		UpstreamBranch:  mo.Some(sourceBranch),
		UpstreamOID:     mo.Some("local-tip"),
		UpstreamGone:    false,
		UpstreamUnknown: false,
		Remote:          mo.Some(remote),
		Remotes:         []string{remote},
		Ahead:           0,
		Behind:          0,
		HasConflicts:    false,
		ConflictFiles:   nil,
		BaseRef:         mo.Some(targetRef),
		DefaultBaseRef:  mo.Some(targetRef),
		CompareRefs:     []string{targetRef, publishedRef},
		LocalBranches:   []string{sourceBranch, targetBranch},
		HistoryError:    mo.None[string](),
	}
}

func expectState(t *testing.T, f fixture, state gitops.CheckoutState) *gomock.Call {
	t.Helper()
	return f.git.EXPECT().
		InspectState(t.Context(), canonicalRoot, mo.None[string](), checkoutBinding().WorktreeBaseRef).
		Return(state, nil)
}

func backend(name string, kind driver.Kind, available bool) CatalogBackend {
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
		Diagnostic: mo.None[string](),
	}
}

// TestCheckoutMutationsSerializeByPhysicalRoot exercises aliased and independent checkouts concurrently.
func TestCheckoutMutationsSerializeByPhysicalRoot(t *testing.T) {
	t.Parallel()

	// Arrange three requests, two of which authorize to the same physical checkout.
	f := setup(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const aliasRoot, separateRoot = "/alias", "/another-checkout"
	session := mo.None[string]()
	firstPaths, aliasPaths, separatePaths := []string{"first"}, []string{"alias"}, []string{"another"}
	firstStarted, firstFinished := make(chan struct{}), make(chan struct{})
	aliasAuthorized, separateFinished := make(chan struct{}), make(chan struct{})
	f.auth.EXPECT().AuthorizeCheckout(ctx, taskAuthorization(taskID, session, root)).Return(checkoutBinding(), nil)
	f.auth.EXPECT().AuthorizeCheckout(ctx, taskAuthorization(taskID, session, aliasRoot)).DoAndReturn(
		func(context.Context, CheckoutAuthTarget) (AuthorizedCheckout, error) {
			close(aliasAuthorized)
			return checkoutBinding(), nil
		},
	)
	separate := checkoutBinding()
	separate.Root = separateRoot
	f.auth.EXPECT().AuthorizeCheckout(ctx, taskAuthorization(taskID, session, separateRoot)).Return(separate, nil)
	f.git.EXPECT().Stage(ctx, canonicalRoot, firstPaths, false).DoAndReturn(
		func(context.Context, string, []string, bool) error {
			close(firstStarted)
			defer close(firstFinished)
			select {
			case <-separateFinished:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	)
	f.git.EXPECT().Stage(ctx, canonicalRoot, aliasPaths, false).DoAndReturn(
		func(context.Context, string, []string, bool) error {
			select {
			case <-firstFinished:
			default:
				t.Error("two Git writes to the same physical checkout overlapped")
			}
			return nil
		},
	)
	f.git.EXPECT().Stage(ctx, separateRoot, separatePaths, false).DoAndReturn(
		func(context.Context, string, []string, bool) error {
			close(separateFinished)
			return nil
		},
	)
	f.live.EXPECT().NotifyGitChanged(canonicalRoot).Times(2)
	f.live.EXPECT().NotifyGitChanged(separateRoot)

	// Act by holding the first request while an alias and a separate checkout submit writes.
	done := make(chan error, 3)
	stage := func(requestedRoot string, paths []string) {
		done <- f.s.Stage(ctx, web.GitPathSelectionCommand{
			Checkout: taskCheckout(taskID, session, requestedRoot),
			Paths:    paths,
			All:      false,
		})
	}
	go stage(root, firstPaths)
	select {
	case <-firstStarted:
	case <-ctx.Done():
		t.Fatal("first write did not start")
	}
	go stage(aliasRoot, aliasPaths)
	select {
	case <-aliasAuthorized:
	case <-ctx.Done():
		t.Fatal("alias was not authorized")
	}
	go stage(separateRoot, separatePaths)

	// Assert the independent checkout can finish before the first and all three writes succeed.
	for range 3 {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-ctx.Done():
			t.Fatal("checkout writes did not complete")
		}
	}
}

// TestWritingBackendsListsEligibleConfiguredWriters keeps unavailable eligible backends visible in priority order.
func TestWritingBackendsListsEligibleConfiguredWriters(t *testing.T) {
	t.Parallel()

	// Arrange an unsorted catalog with multiple driver priorities, an ineligible driver, and an unavailable backend.
	f := setup(t)
	unavailable := backend("z-writer", writerKind, false)
	unavailable.Diagnostic = mo.Some("binary missing")
	f.catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
		backend("a-secondary", secondaryWriterKind, true),
		unavailable,
		backend("terminal", "other", true),
		backend("m-writer", writerKind, true),
	})

	// Act by listing the writing backends.
	got, err := f.s.WritingBackends(t.Context())

	// Assert higher-priority drivers precede lower-priority ones, sorted alphabetically within each driver.
	require.NoError(t, err)
	assert.Equal(t, []gitops.WritingBackend{
		{Name: "m-writer", Available: true, Diagnostic: mo.None[string]()},
		{Name: "z-writer", Available: false, Diagnostic: unavailable.Diagnostic},
		{Name: "a-secondary", Available: true, Diagnostic: mo.None[string]()},
	}, got)
}

// TestValidateWritingSettings validates effective configured driver eligibility without requiring live availability.
func TestValidateWritingSettings(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, backend string
		invalid       bool
	}{
		{name: "automatic", backend: "", invalid: false},
		{name: "eligible-unavailable", backend: "writer", invalid: false},
		{name: "ineligible", backend: "terminal", invalid: true},
		{name: "missing", backend: "missing", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange the effective project preferences and a live catalog if a backend is named.
			f := setup(t)
			validate := ValidateWritingSettings(f.catalog, []TextGeneratorRegistration{
				{Driver: writerKind, Generator: f.gen},
			})
			if tc.backend != "" {
				f.catalog.EXPECT().Backends(t.Context()).Return([]CatalogBackend{
					backend("terminal", "other", true), backend("writer", writerKind, false),
				})
			}
			effective := map[string]settings.Value{gitops.FieldBackend: settings.StringValue(tc.backend)}

			// Act by validating an inherited backend.
			got := validate(t.Context(), settings.ScopeProject, effective, nil)

			// Assert that only unknown or ineligible backend names are rejected.
			if tc.invalid {
				require.Len(t, got, 1)
				assert.Equal(t, gitops.FieldBackend, got[0].Field)
			} else {
				assert.Empty(t, got)
			}
		})
	}
}
