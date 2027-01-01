package webfile

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/samber/mo"

	web "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/fileref"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// maxDocumentFileLinks caps the number of grants issued from links inside one Markdown preview.
const maxDocumentFileLinks = 500

// Service owns the bounded grant set for this daemon.
type Service struct {
	browser       NavigationFS
	checkouts     RootVerifier
	reader        HostFileReader
	hostWriter    HostFileWriter
	projectWriter ProjectFileWriter
	resolver      BrowserPathResolver
	blame         FileBlameReader
	grants        *grantStore       // Bounded LRU cache of active origin-scoped file grants.
	homeDir       string            // User home directory used to resolve tilde-prefixed file links.
	hostUser      mo.Option[string] // Daemon OS username resolved at startup.
}

// Service serves file previews, conditional atomic writes, and lifecycle grant revocation.
var (
	_ codenav.Access              = (*Service)(nil)
	_ web.FileUsecase             = (*Service)(nil)
	_ lifecycle.Files             = (*Service)(nil)
	_ webmonitor.FileGrantIssuer  = (*Service)(nil)
	_ workbench.CheckoutFileSaver = (*Service)(nil)
)

// New creates an empty grant set.
func New(
	reader HostFileReader,
	hostWriter HostFileWriter,
	projectWriter ProjectFileWriter,
	now func() time.Time,
	homeDir string,
	hostUser mo.Option[string],
	resolver BrowserPathResolver,
	invalidations GrantInvalidationPublisher,
	blame FileBlameReader,
	browser NavigationFS,
	checkouts RootVerifier,
) *Service {
	return &Service{
		browser:       browser,
		checkouts:     checkouts,
		reader:        reader,
		hostWriter:    hostWriter,
		projectWriter: projectWriter,
		resolver:      resolver,
		blame:         blame,
		grants:        newGrantStore(now, invalidations),
		homeDir:       homeDir,
		hostUser:      hostUser,
	}
}

// AvailableFiles checks each authorized path once per batch, including negative results.
func (s *Service) AvailableFiles(ctx context.Context, tokens []string) web.FileAvailability {
	available := make([]string, 0, len(tokens))
	expired := make([]string, 0)
	checked := make(map[string]bool)
	for _, token := range tokens {
		if ctx.Err() != nil {
			break
		}
		key, ok := s.grants.lookup(token)
		if !ok {
			expired = append(expired, token)
			continue
		}
		regular, known := checked[key.path]
		if !known {
			regular = s.reader.IsRegular(key.path)
			checked[key.path] = regular
		}
		if regular {
			available = append(available, token)
		}
	}
	return web.FileAvailability{
		Available: available,
		Expired:   expired,
	}
}

// RevokeOrigins invalidates file grants for committed deletions without changing host files.
func (s *Service) RevokeOrigins(taskIDs, sessionIDs []string) {
	s.grants.revoke(func(key grantKey) bool {
		origin := key.origin
		sessionID, selected := key.sessionID.Get()
		return (selected && slices.Contains(sessionIDs, sessionID)) ||
			(origin.Kind == web.FileOriginTask && slices.Contains(taskIDs, origin.ID)) ||
			(origin.Kind == web.FileOriginSession && slices.Contains(sessionIDs, origin.ID))
	})
}

// IssueGrant checks path policy without opening the referenced file.
func (s *Service) IssueGrant(origin web.FileOrigin, resolvedPath string) string {
	return s.issueGrant(grantKey{
		origin:       origin,
		sessionID:    mo.None[string](),
		admission:    grantAdmissionHost,
		path:         resolvedPath,
		root:         "",
		checkoutID:   "",
		isReadOnly:   false,
		worktreePath: mo.None[string](),
		relativePath: "",
	})
}

// issueGrant applies the shared lexical check before issuing a bounded grant.
func (s *Service) issueGrant(key grantKey) string {
	if key.path == "" || s.reader.IsDenied(key.path) {
		return ""
	}
	return s.grants.issue(key)
}

// InspectFile reads at most the preview limit plus one byte.
func (s *Service) InspectFile(ctx context.Context, token string) (web.FileInspectView, error) {
	key, source, err := s.openSourceBytes(ctx, token)
	if err != nil {
		return web.FileInspectView{}, err
	}
	hash := mo.None[string]()
	if source.format.isSource() {
		hash = mo.Some(filerevision.Hash(source.data))
	}
	return s.buildInspectView(token, key, source, hash), nil
}

// buildInspectView projects admitted grant metadata, bounded source bytes, and hash into a FileInspectView.
func (s *Service) buildInspectView(
	token string,
	key grantKey,
	source sourceSnapshot,
	contentHash mo.Option[string],
) web.FileInspectView {
	view := web.FileInspectView{
		ReadOnly:          key.readOnly(),
		HomePath:          mo.EmptyableToOption(s.homeDir),
		HostUser:          s.hostUser,
		Token:             token,
		Origin:            key.origin,
		Name:              filepath.Base(key.path),
		Path:              key.path,
		Size:              source.size,
		MediaType:         source.format.media,
		PreviewKind:       source.format.kind,
		Language:          mo.EmptyableToOption(source.format.language),
		Text:              mo.None[string](),
		ContentHash:       mo.None[string](),
		FileLinks:         nil,
		PreviewLimitBytes: mo.None[int64](),
	}
	if source.format.isSource() {
		view.Text = mo.Some(string(source.data))
		view.ContentHash = contentHash
	}
	switch view.PreviewKind {
	case web.PreviewHTML:
		view.Size = int64(len(source.data))
	case web.PreviewMarkdown:
		view.FileLinks = s.documentLinks(key.origin, source.path, token, view.Text.OrEmpty())
	case web.PreviewOversized:
		view.PreviewLimitBytes = mo.Some(int64(maxTextPreviewBytes))
	case web.PreviewText, web.PreviewImage, web.PreviewPDF, web.PreviewBinary:
		// All remaining formats are complete with the metadata already populated.
	}
	return view
}

// documentLinks resolves local Markdown file references and issues bounded grants for allowed targets.
func (s *Service) documentLinks(
	origin web.FileOrigin,
	currentPath, currentToken, markdown string,
) []web.TranscriptFileLink {
	var links []web.TranscriptFileLink
	for raw, ref := range fileref.Resolve(fileref.MarkdownTargets(markdown), filepath.Dir(currentPath), s.homeDir) {
		// Keep the opening admission for lexical self-links without probing symlink aliases.
		token := currentToken
		if ref.Path != currentPath || token == "" {
			token = s.IssueGrant(origin, ref.Path)
		}
		if token == "" {
			continue
		}
		links = append(links, web.TranscriptFileLink{
			RawTarget: raw,
			Token:     token,
			LineStart: ref.Start,
			LineEnd:   ref.End,
		})
		if len(links) == maxDocumentFileLinks {
			break
		}
	}
	return links
}

// OpenFile transfers an unread descriptor; even binary and oversized files can stream.
func (s *Service) OpenFile(ctx context.Context, token string) (web.OpenedFile, error) {
	key, file, err := s.open(ctx, token)
	if err != nil {
		return web.OpenedFile{}, err
	}
	format := classify(key.path, file.Path)
	return web.OpenedFile{
		Name:       filepath.Base(key.path),
		Path:       key.path,
		Size:       file.Size,
		MediaType:  format.media,
		InlineKind: format.inline,
		Content:    file.Content,
	}, nil
}

// OpenHTMLPreview returns the validated source of an authorized HTML file.
func (s *Service) OpenHTMLPreview(ctx context.Context, token string) (web.HTMLPreview, error) {
	key, file, err := s.open(ctx, token)
	if err != nil {
		return web.HTMLPreview{}, err
	}
	if classify(key.path, file.Path).kind != web.PreviewHTML {
		return web.HTMLPreview{}, errors.Join(web.ErrFilePreviewUnsupported, file.Content.Close())
	}
	data, fallback, readErr := readBoundedText(file, false)
	if ioErr := errors.Join(readErr, file.Content.Close()); ioErr != nil {
		return web.HTMLPreview{}, key.hostError(ioErr)
	}
	if fallback == textOversized {
		return web.HTMLPreview{}, web.ErrFilePreviewTooLarge
	}
	if fallback == textBinary {
		return web.HTMLPreview{}, web.ErrFilePreviewUnsupported
	}
	return web.HTMLPreview{
		Name:    filepath.Base(key.path),
		Content: data,
	}, nil
}

// open validates the grant token and opens the underlying host file.
func (s *Service) open(ctx context.Context, token string) (grantKey, HostFile, error) {
	key, ok := s.grants.lookup(token)
	if !ok {
		return grantKey{}, HostFile{}, web.ErrFileGrantInvalid
	}
	if _, err := s.grantCheckout(ctx, key, false); err != nil {
		return grantKey{}, HostFile{}, err
	}
	file, err := s.reader.Open(ctx, key.path)
	if err != nil {
		return grantKey{}, HostFile{}, key.hostError(err)
	}
	return key, file, nil
}

// mappedHostError pairs a controller-level sentinel error with the original host cause.
type mappedHostError struct {
	kind  error // Controller sentinel error classifying the failure.
	cause error // Original error returned by the host file reader.
}

// Error returns the underlying host error detail when joined, or the sentinel message otherwise.
func (e mappedHostError) Error() string {
	if joined, ok := e.cause.(interface{ Unwrap() []error }); ok {
		if parts := joined.Unwrap(); len(parts) > 1 {
			return parts[len(parts)-1].Error()
		}
	}
	return e.kind.Error()
}

// Unwrap exposes both the controller sentinel error and the original host cause.
func (e mappedHostError) Unwrap() []error { return []error{e.kind, e.cause} }

// hostError maps host reader failures into controller errors while hiding denied grant context.
func (k grantKey) hostError(err error) error {
	switch {
	case errors.Is(err, ErrDenied):
		return web.ErrFileGrantInvalid
	case errors.Is(err, ErrNotFound):
		err = mappedHostError{
			kind:  web.ErrFileNotFound,
			cause: err,
		}
	case errors.Is(err, ErrPermission):
		err = mappedHostError{
			kind:  web.ErrFilePermissionDenied,
			cause: err,
		}
	case errors.Is(err, ErrNonRegular):
		err = mappedHostError{
			kind:  web.ErrFileNonRegular,
			cause: err,
		}
	}
	return &web.FileGrantError{
		Path:   k.path,
		Origin: k.origin,
		Err:    err,
	}
}
