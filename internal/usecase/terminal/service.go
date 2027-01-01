// Package terminal owns the registry and lifetime of Workbench shell sessions.
package terminal

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/armon/circbuf"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	workspaceuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// Session admission and retention bounds.
const (
	maxTerminals      = 64
	maxScopeTerminals = 16
	replayBytes       = 256 << 10
	idPrefix          = "term_"
	terminalIDBytes   = 16
	titleFormat       = "%s %d"
)

// Service coordinates PTY admission, attachment, and teardown.
type Service struct {
	dirs    DirectoryResolver
	origins SessionOriginReader
	runner  PTYRunner
	// mu protects registry membership, reservations, and shutdown admission.
	mu sync.Mutex
	// pending includes creates that have not resolved their directory yet.
	pending map[*pendingCreate]struct{}
	// sessions includes retired tabs until their PTYs release resources.
	sessions map[string]*session
	// scopes retains admission counters and title sequences while a scope is occupied.
	scopes map[string]*scopeAdmission
	// closing prevents new creates or attachments.
	closing bool
	// closeOnce starts shutdown cleanup exactly once.
	closeOnce sync.Once
	// closed publishes shutdown completion and its result.
	closed chan struct{}
	// closeErr is the result after all registry-owned PTYs are reaped.
	closeErr error
}

// Service owns the terminal registry for HTTP and checkout lifecycle consumers.
var (
	_ workspaceuc.TerminalReleaser = (*Service)(nil)
	_ web.TerminalUsecase          = (*Service)(nil)
	_ lifecycle.Terminals          = (*Service)(nil)
)

// New constructs the terminal registry.
func New(dirs DirectoryResolver, origins SessionOriginReader, runner PTYRunner) *Service {
	return &Service{
		dirs:      dirs,
		origins:   origins,
		runner:    runner,
		mu:        sync.Mutex{},
		pending:   make(map[*pendingCreate]struct{}),
		sessions:  make(map[string]*session),
		scopes:    make(map[string]*scopeAdmission),
		closing:   false,
		closeOnce: sync.Once{},
		closed:    make(chan struct{}),
		closeErr:  nil,
	}
}

// ListTerminals returns existing tabs independently of current launch eligibility.
func (s *Service) ListTerminals(ctx context.Context, target web.ReviewTarget) (web.TerminalList, error) {
	list := web.TerminalList{
		CWD:         mo.None[string](),
		Sessions:    []web.TerminalSession{},
		LaunchError: nil,
	}
	origin, err := s.lookupScope(ctx, target)
	if target.WorktreePath.IsNone() && errors.Is(err, workspace.ErrNoWorkingDirectory) {
		list.LaunchError = err
		return list, nil
	}
	if err != nil {
		return web.TerminalList{}, err
	}
	list.CWD = mo.Some(origin.cwd)
	s.mu.Lock()
	for _, tab := range s.sessions {
		if !tab.retired && tab.info.CWD == origin.cwd {
			list.Sessions = append(list.Sessions, tab.snapshot())
		}
	}
	closing := s.closing
	s.mu.Unlock()
	slices.SortFunc(list.Sessions, func(a, b web.TerminalSession) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	if closing {
		list.LaunchError = web.ErrTerminalShutdown
	} else if target.WorktreePath.IsNone() {
		list.LaunchError = s.verify(ctx, origin)
	}
	return list, nil
}

// CreateTerminal reserves admission before performing any lookup or spawning a shell.
func (s *Service) CreateTerminal(ctx context.Context, req web.CreateTerminalRequest) (web.TerminalSession, error) {
	createCtx, cancel := context.WithCancel(ctx)
	p := &pendingCreate{
		cancel:     cancel,
		done:       make(chan struct{}),
		cwd:        mo.None[string](),
		reserved:   false,
		cleanupErr: nil,
	}
	s.mu.Lock()
	switch {
	case s.closing:
		s.mu.Unlock()
		cancel()
		return web.TerminalSession{}, web.ErrTerminalShutdown
	case len(s.sessions)+len(s.pending) >= maxTerminals:
		s.mu.Unlock()
		cancel()
		return web.TerminalSession{}, web.ErrTerminalLimit
	}
	s.pending[p] = struct{}{}
	s.mu.Unlock()
	defer s.finishCreate(p)

	origin, err := s.lookupScope(createCtx, req.Target)
	if err != nil {
		return web.TerminalSession{}, err
	}
	if bindErr := s.bindDirectory(createCtx, p, origin.cwd); bindErr != nil {
		return web.TerminalSession{}, bindErr
	}
	if verifyErr := s.verify(createCtx, origin); verifyErr != nil {
		return web.TerminalSession{}, verifyErr
	}
	if reserveErr := s.reserve(createCtx, p, origin.cwd); reserveErr != nil {
		return web.TerminalSession{}, reserveErr
	}
	ring, err := circbuf.NewBuffer(replayBytes)
	if err != nil {
		return web.TerminalSession{}, fmt.Errorf("allocate terminal replay: %w", err)
	}
	cols, rows := req.Size.Dimensions()
	proc, err := s.runner.Start(createCtx, PTYSpec{
		Dir:  origin.cwd,
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		return web.TerminalSession{}, err
	}

	s.mu.Lock()
	if err = createCtx.Err(); err != nil {
		s.mu.Unlock()
		p.cleanupErr = proc.Close()
		return web.TerminalSession{}, errors.Join(err, p.cleanupErr)
	}
	slot := s.scopes[origin.cwd]
	slot.lastTitle++
	title := filepath.Base(proc.Shell())
	if slot.lastTitle > 1 {
		title = fmt.Sprintf(titleFormat, title, slot.lastTitle)
	}
	info := web.TerminalSession{
		ID:        newTerminalID(),
		CWD:       origin.cwd,
		Title:     title,
		Shell:     proc.Shell(),
		Status:    web.TerminalRunning,
		ExitCode:  mo.None[int](),
		CreatedAt: time.Now().UTC(),
	}
	tab := newSession(info, proc, ring)
	s.sessions[info.ID] = tab
	// Transfer the reservation rather than counting a published session twice.
	p.reserved = false
	delete(s.pending, p)
	s.mu.Unlock()
	tab.run(context.WithoutCancel(ctx))
	return info, nil
}

// bindDirectory makes an in-flight create visible to directory teardown before launch checks.
func (s *Service) bindDirectory(ctx context.Context, p *pendingCreate, cwd string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.cwd = mo.Some(cwd)
	return nil
}

// reserve claims a directory slot before the PTY runner is called.
func (s *Service) reserve(ctx context.Context, p *pendingCreate, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	slot := s.scopes[key]
	if slot == nil {
		slot = &scopeAdmission{}
		s.scopes[key] = slot
	}
	if slot.count >= maxScopeTerminals {
		return web.ErrTerminalLimit
	}
	slot.count++
	p.reserved = true
	return nil
}

// finishCreate releases failed reservations and wakes teardown waiting for a racing launch.
func (s *Service) finishCreate(p *pendingCreate) {
	p.cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, p)
	if p.reserved {
		s.releaseScope(p.cwd.OrEmpty())
	}
	close(p.done)
}

// releaseScope requires the registry lock and frees the scope once its last slot is returned.
func (s *Service) releaseScope(key string) {
	slot := s.scopes[key]
	slot.count--
	if slot.count == 0 {
		delete(s.scopes, key)
	}
}

// AttachTerminal atomically replaces the previous interactive view and captures replay.
func (s *Service) AttachTerminal(
	ctx context.Context,
	id string,
	size mo.Option[web.TerminalSize],
) (web.TerminalAttachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, web.ErrTerminalShutdown
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tab := s.sessions[id]
	if tab == nil || tab.retired {
		return nil, web.ErrUnknownTerminal
	}
	return tab.attach(size)
}

// CloseTerminal retires the tab before waiting for its PTY to terminate.
func (s *Service) CloseTerminal(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	tab := s.sessions[id]
	if tab == nil || tab.retired {
		s.mu.Unlock()
		return web.ErrUnknownTerminal
	}
	tab.retired = true
	tab.revoke()
	s.mu.Unlock()
	return s.stop(tab)
}

// CloseDirectoryTree drains terminal processes rooted under the selected checkout.
func (s *Service) CloseDirectoryTree(ctx context.Context, rootDir string) error {
	s.mu.Lock()
	tabs, pending := s.retire(func(cwd string) bool { return workspace.ContainsPath(rootDir, cwd) })
	s.mu.Unlock()
	if len(tabs)+len(pending) == 0 {
		return ctx.Err()
	}
	// Let PTY cleanup finish even if the caller can no longer wait for it.
	done := make(chan error, 1)
	go func() { done <- s.stopAll(tabs, pending) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CloseDirectories drains exact directory pools that lost their last owner.
func (s *Service) CloseDirectories(ctx context.Context, cwds []string) {
	paths := make(map[string]struct{}, len(cwds))
	for _, cwd := range cwds {
		if cwd != "" {
			paths[cwd] = struct{}{}
		}
	}
	s.mu.Lock()
	tabs, pending := s.retire(func(cwd string) bool { _, ok := paths[cwd]; return ok })
	s.mu.Unlock()
	if err := s.stopAll(tabs, pending); err != nil {
		slog.ErrorContext(ctx, "close orphaned directory terminals", "error", err)
	}
}

// BeginShutdown revokes interactive connections before the HTTP servers drain.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.closing = true
	s.retire(nil)
}

// Close stops all owned shells and waits for pending creates to settle.
func (s *Service) Close(ctx context.Context) error {
	s.BeginShutdown()
	s.closeOnce.Do(func() {
		s.mu.Lock()
		tabs, pending := s.retire(nil)
		s.mu.Unlock()
		go func() { s.closeErr = s.stopAll(tabs, pending); close(s.closed) }()
	})
	select {
	case <-s.closed:
		return s.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// retire requires the registry lock; nil matches all directories and unbound creates.
func (s *Service) retire(matches func(string) bool) (tabs []*session, pending []*pendingCreate) {
	for p := range s.pending {
		if cwd, bound := p.cwd.Get(); matches == nil || (bound && matches(cwd)) {
			p.cancel()
			pending = append(pending, p)
		}
	}
	for _, tab := range s.sessions {
		if matches == nil || matches(tab.info.CWD) {
			tab.retired = true
			tab.revoke()
			tabs = append(tabs, tab)
		}
	}
	return tabs, pending
}

// stopAll tears down independent shells in parallel, then waits for canceled creates to reap.
func (s *Service) stopAll(tabs []*session, pending []*pendingCreate) error {
	errs := make([]error, len(tabs)+len(pending))
	var stops sync.WaitGroup
	for i, tab := range tabs {
		stops.Go(func() { errs[i] = s.stop(tab) })
	}
	for i, p := range pending {
		<-p.done
		errs[len(tabs)+i] = p.cleanupErr
	}
	stops.Wait()
	return errors.Join(errs...)
}

// stop releases the slot after all ownership of the PTY has been settled.
func (s *Service) stop(tab *session) error {
	err := tab.proc.Close()
	<-tab.done
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[tab.info.ID]; ok {
		delete(s.sessions, tab.info.ID)
		s.releaseScope(tab.info.CWD)
	}
	return err
}

// scopeAdmission counts occupied slots and numbers tabs over the scope's lifetime.
type scopeAdmission struct {
	// count includes both pending reservations and published terminals.
	count int
	// lastTitle is the last allocated title ordinal.
	lastTitle int
}

// pendingCreate registers a potentially racing launch before directory lookup.
type pendingCreate struct {
	// cancel invalidates admission on deletion or shutdown.
	cancel context.CancelFunc
	// done marks release or transfer of the reservation.
	done chan struct{}
	// cwd is bound before live launch checks, making the request visible to directory teardown.
	cwd mo.Option[string]
	// reserved reports whether this request has claimed a slot in its directory pool.
	reserved bool
	// cleanupErr is published by done when a canceled create had already started a shell.
	cleanupErr error
}

// newTerminalID allocates an opaque identifier for a tab.
func newTerminalID() string {
	var raw [terminalIDBytes]byte
	_, _ = rand.Read(raw[:]) // Go's system CSPRNG always fills the buffer or terminates the process.
	return idPrefix + hex.EncodeToString(raw[:])
}
