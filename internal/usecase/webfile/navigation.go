package webfile

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Navigation provides file grants and verified checkout access for symbol queries.
type Navigation struct {
	*Service
	browser   NavigationFS
	checkouts gitops.CheckoutAuthorizer
}

// Navigation serves both symbol queries and viewer operations requiring live authorization.
var (
	_ codenav.Access  = (*Navigation)(nil)
	_ web.FileUsecase = (*Navigation)(nil)
	// Embedding the file service preserves its existing grant and checkout contracts.
	_ lifecycle.Files                 = (*Navigation)(nil)
	_ liveworkspace.FileGrantResolver = (*Navigation)(nil)
	_ webmonitor.FileGrantIssuer      = (*Navigation)(nil)
	_ workbench.CheckoutFileSaver     = (*Navigation)(nil)
)

// NewNavigation connects viewer grants with browser and live review admission.
func NewNavigation(files *Service, browser NavigationFS, checkouts gitops.CheckoutAuthorizer) *Navigation {
	return &Navigation{
		Service:   files,
		browser:   browser,
		checkouts: checkouts,
	}
}

// OpenNavigation verifies the source before exposing a request-scoped workspace.
func (n *Navigation) OpenNavigation(ctx context.Context, selection codenav.Selection) (codenav.Source, error) {
	key, err := n.sourceKey(ctx, selection)
	if err != nil {
		return codenav.Source{}, err
	}
	source, err := n.snapshot(ctx, key)
	if err != nil {
		return codenav.Source{}, err
	}
	root := key.root
	if key.scope == grantScopeExternal {
		root = ""
	}
	return codenav.Source{
		Root: root,
		Path: source.path,
		Raw:  string(source.data),
		Files: &navigationWorkspace{
			nav:      n,
			source:   key,
			physical: source.path,
			token:    selection.Token,
		},
	}, nil
}

// sourceKey revalidates the original owner before allowing discovery under a checkout.
func (n *Navigation) sourceKey(ctx context.Context, s codenav.Selection) (grantKey, error) {
	if s.Token != "" {
		key, ok := n.grants.lookup(s.Token)
		if !ok {
			return grantKey{}, web.ErrFileGrantInvalid
		}
		switch key.scope {
		case grantScopeHost, grantScopeExternal:
			_, err := n.grantCheckout(ctx, key)
			return key, err
		case grantScopeProject:
			resolved, err := n.resolver.ResolveProjectFile(ctx, key.browserOwner(), key.relativePath)
			if err != nil {
				return grantKey{}, browserAdmissionError(err)
			}
			if resolved.Root != key.root || resolved.Path != key.path {
				return grantKey{}, workspace.ErrStaleCheckout
			}
			return key, nil
		case grantScopeReview:
			s = key.reviewSelection()
		default:
			return grantKey{}, web.ErrFileGrantInvalid
		}
	}
	return n.reviewKey(ctx, s)
}

// checkoutTarget pins a live review selection to the root shown in the viewer.
func checkoutTarget(s codenav.Selection) gitops.CheckoutAuthTarget {
	return gitops.CheckoutAuthTarget{
		TaskID:       mo.EmptyableToOption(s.TaskID),
		SessionID:    s.SessionID,
		ProjectKey:   mo.EmptyableToOption(s.ProjectKey),
		WorktreeID:   s.WorktreeID,
		ExpectedRoot: s.Root,
	}
}

// reviewKey checks the selected live Git root, including sessions working outside the task base.
func (n *Navigation) reviewKey(ctx context.Context, s codenav.Selection) (grantKey, error) {
	auth, err := n.checkouts.AuthorizeCheckout(ctx, checkoutTarget(s))
	if err != nil {
		return grantKey{}, err
	}
	path, err := n.browser.NavigationFile(ctx, auth.Root, s.Path)
	if err != nil {
		if errors.Is(err, ErrInvalidPath) {
			return grantKey{}, web.ErrBrowserInvalidInput
		}
		return grantKey{}, browserAdmissionError(err)
	}
	origin := web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   s.TaskID,
	}
	scope := grantScopeReview
	if s.ProjectKey != "" {
		origin = web.FileOrigin{
			Kind: web.FileOriginProject,
			ID:   s.ProjectKey,
		}
		scope = grantScopeProject
	}
	return grantKey{
		origin:       origin,
		scope:        scope,
		sessionID:    s.SessionID.OrEmpty(),
		root:         auth.Root,
		checkoutID:   s.WorktreeID.OrEmpty(),
		relativePath: s.Path,
		path:         path,
	}, nil
}

// snapshot admits only regular bounded source documents using viewer classification.
func (n *Navigation) snapshot(ctx context.Context, key grantKey) (sourceSnapshot, error) {
	file, err := n.reader.Open(ctx, key.path)
	if err != nil {
		return sourceSnapshot{}, key.hostError(err)
	}
	_, source, err := readAndClose(key, file)
	if err != nil {
		return sourceSnapshot{}, err
	}
	if source.format.kind == web.PreviewOversized {
		return sourceSnapshot{}, web.ErrFileTooLarge
	}
	if !source.format.isSource() {
		return sourceSnapshot{}, web.ErrBinaryFile
	}
	return source, nil
}

// navigationWorkspace retains only the original grant identity and its physical source.
type navigationWorkspace struct {
	nav      *Navigation
	source   grantKey // Authorized provenance for sibling grants.
	physical string   // Physical source, even for an aliased viewer path.
	token    string   // Existing viewer token, absent for working diffs.
}

// The request workspace supplies engine inputs and target grants.
var (
	_ codenav.Files     = (*navigationWorkspace)(nil)
	_ codenav.Workspace = (*navigationWorkspace)(nil)
)

// Paths never crawls directories implied only by host or external file names.
func (w *navigationWorkspace) Paths(ctx context.Context) (paths []string, truncated bool, err error) {
	if w.source.root == "" || w.source.scope == grantScopeExternal {
		return nil, false, nil
	}
	return w.nav.browser.NavigationPaths(ctx, w.source.root)
}

// Read supplies normalized logical text after admission.
func (w *navigationWorkspace) Read(ctx context.Context, path string) (string, error) {
	_, source, err := w.admit(ctx, path)
	if err != nil {
		return "", err
	}
	return codenav.LogicalText(string(source.data)), nil
}

// Grant rechecks the target and preserves existing rights on same-file jumps.
func (w *navigationWorkspace) Grant(ctx context.Context, path string) (codenav.Target, error) {
	key, _, err := w.admit(ctx, path)
	if err != nil {
		return codenav.Target{}, err
	}
	token := w.token
	if token == "" || path != w.physical {
		token = w.nav.issueGrant(key)
	}
	if token == "" {
		return codenav.Target{}, web.ErrFileGrantInvalid
	}
	display := path
	if key.scope == grantScopeProject || key.scope == grantScopeReview {
		display = key.relativePath
	}
	return codenav.Target{
		Token:       token,
		DisplayPath: display,
		ReadOnly:    key.scope == grantScopeExternal,
	}, nil
}

// admit keeps in-root candidates subject to project policy even if host policy would permit them.
func (w *navigationWorkspace) admit(ctx context.Context, path string) (grantKey, sourceSnapshot, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return grantKey{}, sourceSnapshot{}, web.ErrFileGrantInvalid
	}
	key := w.source
	if path != w.physical {
		key.path = path
		rel, err := filepath.Rel(key.root, path)
		if key.root != "" && key.scope != grantScopeExternal && err == nil && filepath.IsLocal(rel) {
			key.relativePath = filepath.ToSlash(rel)
			if _, err = w.nav.browser.NavigationFile(ctx, key.root, key.relativePath); err != nil {
				return grantKey{}, sourceSnapshot{}, browserAdmissionError(err)
			}
		} else {
			key.scope = grantScopeExternal
		}
	}
	source, err := w.nav.snapshot(ctx, key)
	if err == nil && source.path != path {
		return grantKey{}, sourceSnapshot{}, web.ErrFileGrantInvalid
	}
	return key, source, err
}
