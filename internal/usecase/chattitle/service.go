package chattitle

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
	"github.com/n-r-w/subfleet/internal/pkg/texthygiene"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Concurrency, timeout, and structured log constants for background chat title generation.
const (
	maxConcurrent               = 2
	generationTimeout           = 45 * time.Second
	logResolveSettingsFailed    = "resolve chat title settings failed"
	logLoadFirstPromptFailed    = "load first prompt for chat title failed"
	logSkipUnusablePrompt       = "skipping chat title generation for unusable first prompt"
	logGenerationFailed         = "chat title generation failed"
	logEmptyGeneratedTitle      = "chat title generator returned empty normalized title"
	logApplyTitleFailed         = "apply generated chat title failed"
	logAppliedGeneratedTitle    = "applied generated chat title"
	logSkippedStaleTitleUpdate  = "skipped generated chat title because provenance changed"
	errNoBackendSuffixSeparator = ": "
	diagnosticJoinSeparator     = "\n"
)

// Service executes bounded background chat title generation and exposes status diagnostics.
type Service struct {
	repo     Repository
	settings SettingsReader
	textGen  TextRunner
	live     LiveNotifier
	diag     *Diagnostics
	// timeout bounds each individual one-shot generation call.
	timeout time.Duration
	// now returns the current wall clock for failure timestamps.
	now func() time.Time
	// sem limits concurrent background title generations across the daemon.
	sem chan struct{}
	// mu guards closing and tasks.
	mu sync.Mutex
	// closing rejects new triggers once shutdown begins.
	closing bool
	// tasks tracks active per-task cancel functions for deduplication and rename cancellation.
	tasks map[string]context.CancelFunc
	// wg tracks active background worker goroutines for clean shutdown draining.
	wg sync.WaitGroup
}

// Assert Service satisfies execution notification and Web Workbench status contracts.
var (
	_ executionuc.TitleNotifier = (*Service)(nil)
	_ web.ChatTitleUsecase      = (*Service)(nil)
)

// New constructs a chat title service with bounded concurrency and shared diagnostics state.
func New(
	repo Repository,
	settings SettingsReader,
	textGen TextRunner,
	live LiveNotifier,
	diag *Diagnostics,
) *Service {
	return &Service{
		repo:     repo,
		settings: settings,
		textGen:  textGen,
		live:     live,
		diag:     diag,
		timeout:  generationTimeout,
		now:      time.Now,
		sem:      make(chan struct{}, maxConcurrent),
		mu:       sync.Mutex{},
		closing:  false,
		tasks:    make(map[string]context.CancelFunc),
		wg:       sync.WaitGroup{},
	}
}

// TriggerInitialTitle schedules one asynchronous title generation for attemptID of taskID.
func (s *Service) TriggerInitialTitle(taskID string, attemptID int64) {
	if taskID == "" || attemptID <= 0 {
		return
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	if _, exists := s.tasks[taskID]; exists {
		s.mu.Unlock()
		return
	}
	taskCtx, cancel := context.WithCancel(context.Background())
	s.tasks[taskID] = cancel
	s.wg.Add(1)
	s.mu.Unlock()

	go s.run(taskCtx, cancel, taskID, attemptID)
}

// CancelTask cancels any in-flight or queued background title generation for taskID.
func (s *Service) CancelTask(taskID string) {
	s.mu.Lock()
	cancel := s.tasks[taskID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// BeginShutdown stops admitting new triggers and cancels all active background generations.
func (s *Service) BeginShutdown() {
	s.mu.Lock()
	s.closing = true
	cancels := make([]context.CancelFunc, 0, len(s.tasks))
	for _, cancel := range s.tasks {
		cancels = append(cancels, cancel)
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// Close cancels active generations and waits until all background workers exit.
func (s *Service) Close() error {
	s.BeginShutdown()
	s.wg.Wait()
	return nil
}

// ChatTitleStatus returns eligible backends, single-source prompt framing, and any recent failure.
func (s *Service) ChatTitleStatus(ctx context.Context) web.ChatTitleStatus {
	tpl := domainchattitle.PromptTemplate()
	return web.ChatTitleStatus{
		Backends: s.textGen.Backends(ctx),
		PromptTemplate: web.ChatTitlePromptTemplate{
			BeforeInstructions:      tpl.BeforeInstructions,
			AfterInstructions:       tpl.AfterInstructions,
			EmptyInstructionsPrompt: tpl.EmptyInstructionsPrompt,
			ProjectPlaceholder:      tpl.ProjectPlaceholder,
		},
		LastFailure: s.diag.Get(),
	}
}

// run executes the bounded background title workflow for one chat attempt.
func (s *Service) run(taskCtx context.Context, cancel context.CancelFunc, taskID string, attemptID int64) {
	defer func() {
		s.mu.Lock()
		delete(s.tasks, taskID)
		s.mu.Unlock()
		cancel()
		s.wg.Done()
	}()

	// Fast global preflight avoids semaphore waits and prompt DB reads while disabled.
	if _, enabled := s.resolveEnabled(taskCtx, taskID, mo.None[string]()); !enabled {
		return
	}

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-taskCtx.Done():
		return
	}

	record, ok, err := s.repo.LoadFirstPrompt(taskCtx, taskID, attemptID)
	if err != nil {
		if taskCtx.Err() == nil {
			slog.WarnContext(
				taskCtx,
				logLoadFirstPromptFailed,
				"task_id",
				taskID,
				"attempt_id",
				attemptID,
				"error",
				err,
			)
		}
		return
	}
	if !ok || record.TitleSource != chat.TitleSourceFallback {
		return
	}

	// Re-resolve one coherent effective settings snapshot after waiting in the queue.
	prefs, enabled := s.resolveEnabled(taskCtx, taskID, record.ProjectKey)
	if !enabled {
		return
	}

	sanitized := texthygiene.RedactLongBase64(
		texthygiene.RedactEmbeddedStructuredBinary(texthygiene.Sanitize(record.Body)),
	)
	prepared, usable := domainchattitle.PreparePrompt(record.Body, sanitized, record.ImageCount)
	if !usable {
		slog.DebugContext(taskCtx, logSkipUnusablePrompt, "task_id", taskID, "attempt_id", attemptID)
		return
	}

	title, ok := s.generateNormalizedTitle(taskCtx, taskID, record.ProjectName, prepared, prefs)
	if !ok {
		return
	}
	s.applyGeneratedTitle(taskCtx, taskID, title)
}

// resolveEnabled resolves chat.title settings for projectKey and reports whether generation is enabled.
func (s *Service) resolveEnabled(
	taskCtx context.Context,
	taskID string,
	projectKey mo.Option[string],
) (domainchattitle.Settings, bool) {
	resolved, err := s.settings.Resolve(taskCtx, domainchattitle.Namespace, projectKey)
	if err != nil {
		if taskCtx.Err() == nil {
			slog.WarnContext(taskCtx, logResolveSettingsFailed, "task_id", taskID, "error", err)
		}
		return domainchattitle.Settings{}, false
	}
	prefs := domainchattitle.DecodeSettings(resolved)
	return prefs, prefs.Enabled
}

// applyGeneratedTitle persists a normalized title via CAS, clears diagnostics, and wakes SSE subscribers.
func (s *Service) applyGeneratedTitle(taskCtx context.Context, taskID, title string) {
	applied, err := s.repo.ApplyGeneratedTitle(taskCtx, taskID, title)
	if err != nil {
		if taskCtx.Err() == nil {
			slog.WarnContext(taskCtx, logApplyTitleFailed, "task_id", taskID, "error", err)
		}
		return
	}
	if !applied {
		slog.DebugContext(taskCtx, logSkippedStaleTitleUpdate, "task_id", taskID)
		return
	}
	s.diag.Clear()
	s.live.NotifyTasksChanged([]string{taskID})
	slog.DebugContext(taskCtx, logAppliedGeneratedTitle, "task_id", taskID)
}

// generateNormalizedTitle runs one timeout-bounded generation, classifies failures, and normalizes output.
func (s *Service) generateNormalizedTitle(
	taskCtx context.Context,
	taskID, projectName, prepared string,
	prefs domainchattitle.Settings,
) (string, bool) {
	genCtx, cancelGen := context.WithTimeout(taskCtx, s.timeout)
	defer cancelGen()

	res, err := s.textGen.Generate(genCtx, domaintextgen.Prompt{
		Backend:      prefs.Backend,
		Model:        mo.EmptyableToOption(prefs.Model),
		Thinking:     mo.EmptyableToOption(prefs.Thinking),
		SystemPrompt: domainchattitle.BuildSystemPrompt(projectName, prefs.Instructions),
		Input:        domainchattitle.WrapFirstPrompt(prepared),
	})
	// Suppress diagnostics and writes whenever the task was canceled, even on a late nil-error return.
	if taskCtx.Err() != nil {
		return "", false
	}
	if err != nil {
		failure := classifyFailure(genCtx, err, res.Backend, s.timeout, s.now().UTC())
		slog.WarnContext(
			taskCtx,
			logGenerationFailed,
			"task_id", taskID,
			"backend", res.Backend,
			"kind", failure.Kind,
			"stderr", failure.Detail,
			"error", err,
		)
		s.diag.Record(failure)
		return "", false
	}

	title := domainchattitle.NormalizeTitle(domaintextgen.CleanOutput(res.Text))
	if title == "" {
		slog.WarnContext(taskCtx, logEmptyGeneratedTitle, "task_id", taskID, "backend", res.Backend)
		s.diag.Record(domainchattitle.Failure{
			Kind:       domainchattitle.FailureEmptyOutput,
			Backend:    mo.EmptyableToOption(res.Backend),
			Detail:     "",
			Timeout:    0,
			OccurredAt: s.now().UTC(),
		})
		return "", false
	}
	return title, true
}

// classifyFailure converts runner errors into typed domain failures while preserving external diagnostics.
func classifyFailure(
	genCtx context.Context,
	err error,
	backend string,
	timeout time.Duration,
	occurredAt time.Time,
) domainchattitle.Failure {
	var diagnostic, stderr string
	if cmdErr, ok := errors.AsType[*domaintextgen.CommandError](err); ok {
		diagnostic = strings.TrimSpace(cmdErr.Diagnostic)
		stderr = strings.TrimSpace(cmdErr.Stderr)
	}
	combined := combineDiagnostics(diagnostic, stderr)
	selected := mo.EmptyableToOption(backend)
	switch {
	case errors.Is(err, domaintextgen.ErrNoBackend):
		detail := ""
		if msg := err.Error(); msg != domaintextgen.ErrNoBackend.Error() {
			detail = strings.TrimSuffix(msg, errNoBackendSuffixSeparator+domaintextgen.ErrNoBackend.Error())
		}
		return domainchattitle.Failure{
			Kind:       domainchattitle.FailureNoBackend,
			Backend:    selected,
			Detail:     detail,
			Timeout:    0,
			OccurredAt: occurredAt,
		}
	case errors.Is(genCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		reportedTimeout := time.Duration(0)
		if errors.Is(genCtx.Err(), context.DeadlineExceeded) {
			reportedTimeout = timeout
		}
		return domainchattitle.Failure{
			Kind:       domainchattitle.FailureTimedOut,
			Backend:    selected,
			Detail:     combined,
			Timeout:    reportedTimeout,
			OccurredAt: occurredAt,
		}
	default:
		return domainchattitle.Failure{
			Kind:       domainchattitle.FailureCommand,
			Backend:    selected,
			Detail:     cmp.Or(combined, err.Error()),
			Timeout:    0,
			OccurredAt: occurredAt,
		}
	}
}

// combineDiagnostics merges distinct provider diagnostics and subprocess stderr without duplicating overlapping text.
func combineDiagnostics(primary, secondary string) string {
	switch {
	case primary == "":
		return secondary
	case secondary == "":
		return primary
	case strings.Contains(primary, secondary):
		return primary
	case strings.Contains(secondary, primary):
		return secondary
	default:
		return primary + diagnosticJoinSeparator + secondary
	}
}
