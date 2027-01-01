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
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

const (
	taskID        = "task"
	root          = "/checkout"
	canonicalRoot = "/physical/checkout"
	sourceBranch  = "feature"
	targetBranch  = "main"
	remote        = "origin"
	targetRef     = "refs/remotes/origin/main"
	sourceRef     = "refs/heads/feature"
	publishedRef  = "refs/remotes/origin/feature"
	remoteURL     = "https://example.test/team/repo.git"
	indexHash     = "reviewed-index"
)

type fixture struct {
	s        *Service
	auth     *MockCheckoutAuthorizer
	git      *MockGitExecutor
	reviews  *MockHostedReviewer
	textGen  *MockTextRunner
	settings *MockSettingsReader
	live     *MockLiveNotifier
}

func setup(t *testing.T) fixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	auth, git := NewMockCheckoutAuthorizer(ctrl), NewMockGitExecutor(ctrl)
	reviews, textGen := NewMockHostedReviewer(ctrl), NewMockTextRunner(ctrl)
	prefs, live := NewMockSettingsReader(ctrl), NewMockLiveNotifier(ctrl)
	s := New(auth, git, reviews, textGen, prefs, live)
	return fixture{
		s:        s,
		auth:     auth,
		git:      git,
		reviews:  reviews,
		textGen:  textGen,
		settings: prefs,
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
			WorktreePath: mo.None[string](),
			Kind:         web.TargetKindTask,
			TaskID:       task,
			SessionID:    session,
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		},
		Root: expectedRoot,
	}
}

// taskAuthorization builds the corresponding expectation at the authorization port.
func taskAuthorization(task string, session mo.Option[string], expectedRoot string) CheckoutAuthTarget {
	return CheckoutAuthTarget{
		WorktreePath: mo.None[string](),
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

// TestWritingBackendsMapsTextRunnerBackends projects eligible backends and diagnostics from TextRunner.
func TestWritingBackendsMapsTextRunnerBackends(t *testing.T) {
	t.Parallel()

	// Arrange an ordered list of available and unavailable backends from the shared text runner.
	f := setup(t)
	diag := mo.Some("binary missing")
	f.textGen.EXPECT().Backends(t.Context()).Return([]domaintextgen.Backend{
		{Name: "m-writer", Available: true, Diagnostic: mo.None[string](), DisplayDiagnostic: mo.None[string]()},
		{Name: "z-writer", Available: false, Diagnostic: diag, DisplayDiagnostic: diag},
	})

	// Act by listing the writing backends.
	got, err := f.s.WritingBackends(t.Context())

	// Assert order, availability, and diagnostics are preserved.
	require.NoError(t, err)
	assert.Equal(t, []gitops.WritingBackend{
		{Name: "m-writer", Available: true, Diagnostic: mo.None[string]()},
		{Name: "z-writer", Available: false, Diagnostic: diag},
	}, got)
}
