package webfile

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
)

// OpenNavigation verifies the source before exposing a request-scoped workspace.
func (s *Service) OpenNavigation(ctx context.Context, selection codenav.Selection) (codenav.Source, error) {
	key, err := s.sourceKey(ctx, selection)
	if err != nil {
		return codenav.Source{}, err
	}
	source, err := s.snapshot(ctx, key)
	if err != nil {
		return codenav.Source{}, err
	}
	if formatErr := navigationError(source.format); formatErr != nil {
		return codenav.Source{}, formatErr
	}
	return codenav.Source{
		Root: key.navigationRoot(),
		Path: source.path,
		Raw:  string(source.data),
		Files: &navigationWorkspace{
			nav:      s,
			source:   key,
			physical: source.path,
			token:    selection.Token,
		},
	}, nil
}

// sourceKey revalidates the original owner before allowing discovery under a checkout.
func (s *Service) sourceKey(ctx context.Context, selection codenav.Selection) (grantKey, error) {
	if selection.Token != "" {
		key, ok := s.grants.lookup(selection.Token)
		if !ok {
			return grantKey{}, web.ErrFileGrantInvalid
		}
		switch key.scope {
		case grantScopeHost, grantScopeExternal:
			_, err := s.grantCheckout(ctx, key)
			return key, err
		case grantScopeProject:
			if err := s.verifyProjectGrant(ctx, key); err != nil {
				return grantKey{}, browserAdmissionError(err)
			}
			return key, nil
		case grantScopeReview:
			return s.reviewKey(ctx, key.reviewCheckout(), key.relativePath)
		default:
			return grantKey{}, web.ErrFileGrantInvalid
		}
	}
	return s.reviewKey(ctx, FileCheckout{
		TaskID:       selection.TaskID,
		SessionID:    selection.SessionID,
		ProjectKey:   mo.EmptyableToOption(selection.ProjectKey),
		WorktreeID:   selection.WorktreeID,
		ExpectedRoot: selection.Root,
	}, selection.Path)
}

// reviewKey checks the selected live Git root, including sessions working outside the task base.
func (s *Service) reviewKey(ctx context.Context, owner FileCheckout, relativePath string) (grantKey, error) {
	err := s.checkouts.VerifyFileRoot(ctx, owner)
	if err != nil {
		return grantKey{}, err
	}
	path, err := s.browser.NavigationFile(ctx, owner.ExpectedRoot, relativePath)
	if err != nil {
		if errors.Is(err, ErrInvalidPath) {
			return grantKey{}, web.ErrBrowserInvalidInput
		}
		return grantKey{}, browserAdmissionError(err)
	}
	origin := web.FileOrigin{
		Kind: web.FileOriginTask,
		ID:   owner.TaskID,
	}
	scope := grantScopeReview
	if project, ok := owner.ProjectKey.Get(); ok {
		origin = web.FileOrigin{
			Kind: web.FileOriginProject,
			ID:   project,
		}
		scope = grantScopeProject
	}
	return grantKey{
		origin:       origin,
		scope:        scope,
		sessionID:    owner.SessionID,
		root:         owner.ExpectedRoot,
		checkoutID:   owner.WorktreeID.OrEmpty(),
		relativePath: relativePath,
		path:         path,
	}, nil
}

// snapshot retains the physical identity for route checks before reporting size limits.
func (s *Service) snapshot(ctx context.Context, key grantKey) (sourceSnapshot, error) {
	file, err := s.reader.Open(ctx, key.path)
	if err != nil {
		return sourceSnapshot{}, key.hostError(err)
	}
	_, source, err := readAndClose(key, file)
	return source, err
}

// navigationError restricts admitted snapshots to bounded source previews.
func navigationError(format formatInfo) error {
	if format.kind == web.PreviewOversized {
		return web.ErrFileTooLarge
	}
	if !format.isSource() {
		return web.ErrBinaryFile
	}
	return nil
}

// navigationWorkspace retains only the original grant identity and its physical source.
type navigationWorkspace struct {
	nav      *Service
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
	root := w.source.navigationRoot()
	if root == "" {
		return nil, false, nil
	}
	return w.nav.browser.NavigationPaths(ctx, root)
}

// Read supplies normalized logical text after admission.
func (w *navigationWorkspace) Read(ctx context.Context, path string) (codenav.Snapshot, error) {
	_, source, err := w.admit(ctx, path)
	if errors.Is(err, web.ErrFileTooLarge) {
		return codenav.Snapshot{
			Path: source.path,
			Text: "",
		}, errors.Join(codenav.ErrFileTooLarge, err)
	}
	if err != nil {
		return codenav.Snapshot{}, err
	}
	return codenav.Snapshot{
		Path: source.path,
		Text: codenav.LogicalText(string(source.data)),
	}, nil
}

// Grant rechecks the target and preserves existing rights on same-file jumps.
func (w *navigationWorkspace) Grant(ctx context.Context, path, physical string) (codenav.Target, error) {
	key, source, err := w.admit(ctx, path)
	if err != nil {
		return codenav.Target{}, err
	}
	if source.path != physical {
		return codenav.Target{}, web.ErrFileGrantInvalid
	}
	// A reveal of the active revision keeps its original grant, even through an alias.
	if physical == w.physical {
		key = w.source
	}
	token := w.token
	if token == "" || physical != w.physical {
		token = w.nav.issueGrant(key)
	}
	if token == "" {
		return codenav.Target{}, web.ErrFileGrantInvalid
	}
	display := physical
	if key.scope == grantScopeProject || key.scope == grantScopeReview {
		display = key.relativePath
	}
	return codenav.Target{
		Text:        codenav.LogicalText(string(source.data)),
		Token:       token,
		DisplayPath: display,
		ReadOnly:    key.readOnly(),
	}, nil
}

// admit keeps in-root candidates subject to project policy even if host policy would permit them.
func (w *navigationWorkspace) admit(ctx context.Context, path string) (grantKey, sourceSnapshot, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return grantKey{}, sourceSnapshot{}, web.ErrFileGrantInvalid
	}
	key := w.source
	rel, rooted := w.relative(path)
	if path != w.physical {
		key.path = path
		switch {
		case !rooted:
			key.scope = grantScopeExternal
		case !key.readOnly():
			key.relativePath = rel
		}
		if rooted {
			if err := w.checkRooted(ctx, rel); err != nil {
				return grantKey{}, sourceSnapshot{}, err
			}
		}
	}
	source, err := w.nav.snapshot(ctx, key)
	if err != nil {
		return grantKey{}, sourceSnapshot{}, err
	}
	if source.path != path {
		// Only an explicit route outside the retained checkout may follow links.
		if rooted || path == w.physical {
			return grantKey{}, sourceSnapshot{}, web.ErrFileGrantInvalid
		}
		if destination, inside := w.relative(source.path); inside {
			if checkErr := w.checkRooted(ctx, destination); checkErr != nil {
				return grantKey{}, sourceSnapshot{}, checkErr
			}
		}
		key.path = source.path
	}
	return key, source, navigationError(source.format)
}

// checkRooted enforces checkout policy on both direct paths and re-entry through external links.
func (w *navigationWorkspace) checkRooted(ctx context.Context, rel string) error {
	_, err := w.nav.browser.NavigationFile(ctx, w.source.root, rel)
	if err != nil {
		return browserAdmissionError(err)
	}
	return nil
}

// relative checks containment even when an external grant cannot authorize discovery.
func (w *navigationWorkspace) relative(path string) (string, bool) {
	root := w.source.root
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	return filepath.ToSlash(rel), err == nil && filepath.IsLocal(rel)
}
