// Package app composes the daemon and manages its lifetime.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/fleet"

	"github.com/n-r-w/subfleet/internal/repository/inspection"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/promptsuggestion"
	"github.com/n-r-w/subfleet/internal/domain/quota"
	domainsettings "github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/infra/antigravity"
	navinfra "github.com/n-r-w/subfleet/internal/infra/codenav"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/infra/fswatch"
	gitopsinfra "github.com/n-r-w/subfleet/internal/infra/gitops"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/hostreview"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/infra/memoryhttp"
	"github.com/n-r-w/subfleet/internal/infra/operationoutput"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/infra/ptyterm"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	lifecyclerepo "github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/repository/memorydb"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	settingsrepo "github.com/n-r-w/subfleet/internal/repository/settings"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	workspacerepo "github.com/n-r-w/subfleet/internal/repository/workspace"
	workstagerepo "github.com/n-r-w/subfleet/internal/repository/workstage"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	chattitleuc "github.com/n-r-w/subfleet/internal/usecase/chattitle"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/codenav"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	lifecycleuc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	projectgroupuc "github.com/n-r-w/subfleet/internal/usecase/projectgroup"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
	settingsuc "github.com/n-r-w/subfleet/internal/usecase/settings"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/suggestions"
	terminaluc "github.com/n-r-w/subfleet/internal/usecase/terminal"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
	workspaceuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
	workstageuc "github.com/n-r-w/subfleet/internal/usecase/workstage"
)

const (
	// listenerNetwork binds the known IPv4 loopback address.
	listenerNetwork = "tcp4"

	// shutdownTimeout bounds graceful HTTP shutdown before forced connection close.
	shutdownTimeout = 5 * time.Second

	// readHeaderTimeout bounds stalled HTTP request headers before body reads begin.
	readHeaderTimeout = 10 * time.Second

	// readTimeout bounds reading the full HTTP request headers and body uniformly across routes.
	readTimeout = 60 * time.Second

	// idleTimeout keeps idle keep-alive connections open longer than standard and bridge client pools.
	idleTimeout = 120 * time.Second

	// reloadReplyTimeout bounds the time a reload can spend writing its completed response.
	reloadReplyTimeout = 2 * time.Second

	// daemonShuttingDown logs the start of graceful daemon shutdown.
	daemonShuttingDown = "subfleet shutting down"
	// daemonStopped logs completion of daemon shutdown and resource cleanup.
	daemonStopped = "subfleet stopped"
)

// Service owns the listener, optional dedicated web listener, MCP server and SQLite state for one daemon run.
//
//go:generate go tool mockgen -destination=managed_mock_test.go -package=app -build_constraint=integration github.com/n-r-w/subfleet/internal/usecase/execution ManagedDriver,AgentHandle,ManagedCommander,ManagedSelector,ManagedSteerer,WaitLimitedDriver,ManagedCompactor
//go:generate go tool mockgen -destination=web_terminal_lan_mock_integration_test.go -package=app -build_constraint=integration github.com/n-r-w/subfleet/internal/controller/web TerminalUsecase
type Service struct {
	executor *executionuc.Service
	// listener is the bound primary IPv4 loopback TCP listener.
	listener *net.TCPListener
	// webListener is the optional dedicated TCP listener for the web monitor.
	webListener *net.TCPListener
	// webMode is the active web monitor access mode ("local" or "lan").
	webMode string
	// webAddr is the resolved authority serving the web monitor.
	webAddr string
	// webHandler serves requests on webListener when a dedicated listener is bound.
	webHandler    http.Handler
	http          *httpcontroller.Service
	mcp           *mcpcontroller.Service
	db            *sqlite.Service
	memory        *memory.Service
	memoryDB      *memorydb.Service
	memoryHTTP    *memoryhttp.Service
	daemon        *daemon.Service
	quota         *quotauc.Service
	suggestions   *suggestions.Service
	chatTitles    *chattitleuc.Service
	taskLifecycle *lifecycleuc.Service
	workspaces    *workspaceuc.Service
	terminals     *terminaluc.Service
	liveWorkspace *liveworkspace.Service
}

// New initializes state and starts listening, ready for one call to Serve.
func New(
	ctx context.Context,
	cfg config.Config,
	load daemon.ConfigLoader,
	level *slog.LevelVar,
	appVersion string,
) (*Service, error) {
	const acpLogDir = "acp-logs"
	storageRoot, err := prepareWorktreeStorage(cfg.WorktreesDir, cfg.StateDir)
	if err != nil {
		return nil, err
	}
	cfg.WorktreesDir = storageRoot
	webListenerCfg, err := cfg.Web.ResolveListener(cfg.Port, env.DefaultWebPort)
	if err != nil {
		return nil, fmt.Errorf("resolve web monitor listener: %w", err)
	}
	acpDriver := acp.New(acpProfiles(filepath.Join(cfg.StateDir, acpLogDir)), appVersion)
	db, err := sqlite.New(ctx, cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("initialize daemon state: %w", err)
	}
	addr := net.JoinHostPort(config.Loopback, strconv.Itoa(cfg.Port))
	listener, err := listen(ctx, listenerNetwork, addr)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("listen on %s: %w", addr, err), db.Close())
	}
	webListener, webMode, webAddr, err := bindWebListener(ctx, webListenerCfg, listener)
	if err != nil {
		return nil, errors.Join(err, listener.Close(), db.Close())
	}
	memoryDB := memorydb.New(ctx, cfg.StateDir)
	memoryHTTP := memoryhttp.New()
	var quotaSvc *quotauc.Service
	var chatTitles *chattitleuc.Service
	closeStartup := func() error {
		return closeStartupResources(quotaSvc, chatTitles, memoryHTTP, webListener, listener, memoryDB, db)
	}
	if sweepErr := acpDriver.SweepStaleArtifacts(ctx); sweepErr != nil {
		return nil, errors.Join(fmt.Errorf("clean stale ACP artifacts: %w", sweepErr), closeStartup())
	}
	piAdapter, codexAdapter := pi.New(), codex.New(appVersion)
	agents := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{
		driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter,
		driver.ACP: acpDriver,
	})
	agDenier := antigravity.NewAuthPathDenier(func() []string {
		return acpDriver.ProtectedPaths(agents.Config())
	})
	hostFiles := hostfile.New(agDenier)
	dirs := projectdir.New(hostFiles)
	runs := runstore.New(db)
	executionStore := executionrepo.New(db, runs)
	queries := inspection.New(db.Reader)
	observations := live.New()
	memSvc := memory.New(memoryDB, queries, observations, memoryHTTP, memoryHTTP, cfg.Memory)
	workflows := workflow.New(runs, observations, dirs, agents, workflow.ActivationText{
		Activation: mcpcontroller.FormatActivation,
		FollowUp:   mcpcontroller.FormatFollowUp,
	})
	gitTextGen := textgenuc.New(agents, []textgenuc.Registration{
		{Driver: driver.PiRPC, Generator: piAdapter},
		{Driver: driver.CodexAppServer, Generator: codexAdapter},
	})
	titleTextGen := textgenuc.New(agents, []textgenuc.Registration{
		{Driver: driver.PiRPC, Generator: piAdapter},
		{Driver: driver.CodexAppServer, Generator: codexAdapter},
		{Driver: driver.ACP, Generator: acpDriver},
	})
	var promptSuggestions *suggestions.Service
	titleDiag := chattitleuc.NewDiagnostics()
	validateSuggestionBackend := titleTextGen.ValidateBackend(promptsuggestion.FieldBackend)
	validateWriting := gitTextGen.ValidateBackend(gitops.FieldBackend)
	settings := settingsuc.New(settingsrepo.New(db), observations, []settingsuc.NamespaceRegistration{
		{Spec: gitops.CommitNamespaceSpec(), Validate: validateWriting, OnChanged: nil},
		{Spec: gitops.ReviewNamespaceSpec(), Validate: validateWriting, OnChanged: nil},
		{Spec: quota.SettingsNamespaceSpec(), Validate: quota.ValidateSettings, OnChanged: nil},
		{
			Spec: promptsuggestion.NamespaceSpec(),
			Validate: func(
				ctx context.Context, scope domainsettings.Scope, effective, overrides map[string]domainsettings.Value,
			) []domainsettings.FieldError {
				issues := validateSuggestionBackend(ctx, scope, effective, overrides)
				if _, ok := promptsuggestion.ParseInterval(effective[promptsuggestion.FieldInterval].String); !ok {
					issues = append(issues, domainsettings.FieldError{
						Field:   promptsuggestion.FieldInterval,
						Message: "Enter a positive whole number of seconds.",
					})
				}
				return issues
			},
			OnChanged: func(_ context.Context, key mo.Option[string]) { promptSuggestions.Reset(key) },
		},
		{
			Spec:     domainchattitle.NamespaceSpec(),
			Validate: titleTextGen.ValidateBackend(domainchattitle.FieldBackend),
			OnChanged: func(context.Context, mo.Option[string]) {
				titleDiag.Clear()
			},
		},
	})
	promptSuggestions = suggestions.New(memSvc, settings, titleTextGen)
	chatTitles = chattitleuc.New(executionStore, settings, titleTextGen, observations, titleDiag)
	quotaSvc, err = quotauc.New(
		ctx,
		cfg,
		map[driver.Kind]quotauc.Collector{
			driver.ACP:            acpDriver,
			driver.CodexAppServer: codexAdapter,
		},
		settings,
		observations,
		observations,
	)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("initialize subscription quota: %w", err), closeStartup())
	}

	executor := executionuc.New(
		executionStore,
		queries,
		dirs,
		agents,
		workflows,
		observations,
		map[driver.Kind]executionuc.Driver{
			driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter,
			driver.ACP: acpDriver,
		},
	)
	executor.ConfigureQuotaNotifier(quotaSvc)
	executor.ConfigureTitleNotifier(chatTitles)
	executor.ConfigureSuggestions(promptSuggestions)
	operatorService := operator.New(queries, observations, dirs, workflows, runs, map[driver.Kind]operator.LaunchReader{
		driver.PiRPC: pi.SavedSelections, driver.CodexAppServer: codex.SavedSelections,
		driver.ACP: acpDriver.SavedSelections,
	})
	git := gitworktree.New(hostFiles, 0)
	workspaceStore := workspacerepo.New(db, executionStore)
	checkouts := checkout.New(workspaceStore, dirs, git)
	terminals := terminaluc.New(checkouts, queries, ptyterm.New())
	workspaces := workspaceuc.New(
		workspaceOptions(storageRoot),
		workspaceStore,
		git,
		dirs,
		operationoutput.New(workspaceOutputDir(cfg.StateDir)),
		agents,
		executor,
		observations,
		memSvc,
		terminals,
	)
	executor.ConfigureCheckoutInspector(git)
	if recoveryErr := recoverWorkspaces(ctx, workspaces); recoveryErr != nil {
		return nil, errors.Join(recoveryErr, closeStartup())
	}
	homeDir := projectdir.HomePath().OrEmpty()
	hostUser := projectdir.HostUser()
	browser := projectdir.NewBrowser(hostFiles, homeDir)
	fileBrowser := filebrowser.New(checkouts, browser)
	gitOpsAdapter := gitopsinfra.New(hostFiles, git)
	webFiles := webfile.New(
		hostFiles,
		hostFiles,
		browser,
		time.Now,
		homeDir,
		hostUser,
		fileBrowser,
		observations,
		gitOpsAdapter,
	)
	reviewFiles := projectdir.NewReview(hostFiles, homeDir)
	reviewer := workbench.NewReviewer(
		queries,
		reviewFiles,
		git,
		checkouts,
		gitOpsAdapter,
		checkouts,
		webFiles,
		hostUser,
	)
	gitOps := gitopsuc.New(reviewer, gitOpsAdapter, hostreview.New(), gitTextGen, settings, observations)
	registrations := registration.New(db)
	if resetErr := registrations.ResetManaged(ctx); resetErr != nil {
		return nil, errors.Join(fmt.Errorf("reset managed bindings: %w", resetErr), closeStartup())
	}
	orchestrators := orchestrator.New(registrations, dirs, observations, time.Now)
	executor.ConfigureManaged(executionuc.ManagedServices{
		Stops:     executionStore,
		DaemonURL: "http://" + listener.Addr().String(),
		Signals:   observations,
		Bindings:  orchestrators,
		Store:     executionStore,
		Catalog:   agents,
		Workflows: workflows,
	})
	statuses := status.New(queries, executionStore, observations, executor.Shutdown(), time.Now)
	mcpUsecase := mcpuc.New(agents, orchestrators, statuses, executor, workflows, executionStore, observations, memSvc)
	controller := mcpcontroller.New(mcpUsecase, appVersion)
	taskLifecycle := lifecycleuc.New(
		lifecyclerepo.New(db, executionStore),
		executor,
		observations,
		webFiles,
		workflows,
		[]lifecycleuc.MemoryPurger{promptSuggestions, memSvc},
		terminals,
	)
	lifecycle, err := daemon.New(ctx, cfg, load, agents, executor,
		map[driver.Kind]daemon.ManagedAgentManager{
			driver.ACP: acpDriver,
		}, level, controller.RefreshTools, memSvc, observations, quotaSvc, taskLifecycle)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("prepare startup configuration: %w", err), closeStartup())
	}
	if restoreErr := executor.Restore(ctx); restoreErr != nil {
		return nil, errors.Join(fmt.Errorf("restore durable sessions: %w", restoreErr), closeStartup())
	}
	branches := fleet.New(executor)
	if restoreErr := branches.Restore(ctx); restoreErr != nil {
		return nil, errors.Join(fmt.Errorf("restore pending stops: %w", restoreErr), closeStartup())
	}
	hooks := hook.New(agents, orchestrators, statuses, workflows)
	liveWorkspace := liveworkspace.New(
		fswatch.New(fswatch.Config{}),
		liveworkspace.WallClock(),
		fileBrowser,
		webFiles,
		reviewer,
		workspaces,
		reviewFiles,
		observations,
		observations,
		observations,
	)
	monitor := webmonitor.New(queries, observations, map[driver.Kind]webmonitor.LaunchReader{
		driver.PiRPC: pi.SavedSelections, driver.CodexAppServer: codex.SavedSelections,
		driver.ACP: acpDriver.SavedSelections,
	}, webFiles, homeDir, hostUser, git, workspaceStore, liveWorkspace, quotaSvc, executor)
	navigation := webfile.NewNavigation(webFiles, browser, reviewer)
	webCtrl := webcontroller.New(
		monitor,
		navigation,
		lifecycle,
		workbench.New(agents, dirs, queries, executor, branches, workspaces),
		reviewer,
		taskLifecycle,
		workspaces,
		workstageuc.New(workstagerepo.New(db), observations),
		fileBrowser,
		memSvc,
		settings,
		gitOps,
		terminals,
		liveWorkspace,
		quotaSvc,
		projectgroupuc.New(workspaceStore, observations),
		chatTitles,
		promptSuggestions,
		codenav.New(navigation, navinfra.New()),
	)
	var webHandler http.Handler
	if webListener != nil {
		webPort := strconv.Itoa(webListener.Addr().(*net.TCPAddr).Port)
		webHandler = httpcontroller.ProtectWebHandler(webMode, webPort, webCtrl)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	return &Service{
		executor:    executor,
		listener:    listener,
		webListener: webListener,
		webMode:     webMode,
		webAddr:     webAddr,
		webHandler:  webHandler,
		http: httpcontroller.New(
			port,
			mcpwire.Path,
			controller,
			agents,
			operatorService,
			lifecycle,
			hooks,
			webCtrl,
		),
		mcp:           controller,
		db:            db,
		memory:        memSvc,
		memoryDB:      memoryDB,
		memoryHTTP:    memoryHTTP,
		daemon:        lifecycle,
		quota:         quotaSvc,
		suggestions:   promptSuggestions,
		chatTitles:    chatTitles,
		taskLifecycle: taskLifecycle,
		workspaces:    workspaces,
		terminals:     terminals,
		liveWorkspace: liveWorkspace,
	}, nil
}

// closeStartupResources unwinds partially initialized daemon resources when startup fails.
func closeStartupResources(
	quotaSvc *quotauc.Service,
	chatTitles *chattitleuc.Service,
	memoryHTTP *memoryhttp.Service,
	webListener, listener *net.TCPListener,
	memoryDB *memorydb.Service,
	db *sqlite.Service,
) error {
	if quotaSvc != nil {
		quotaSvc.BeginShutdown()
	}
	if chatTitles != nil {
		chatTitles.Close()
	}
	memoryHTTP.CloseIdleConnections()
	var closeErr error
	if webListener != nil {
		closeErr = errors.Join(closeErr, webListener.Close())
	}
	return errors.Join(closeErr, listener.Close(), memoryDB.Close(), db.Close())
}

// bindWebListener binds a dedicated TCP socket when required, or reuses the primary loopback listener.
func bindWebListener(
	ctx context.Context,
	cfg config.WebListener,
	primary *net.TCPListener,
) (listener *net.TCPListener, mode, addr string, err error) {
	if !cfg.Dedicated {
		return nil, config.WebModeLocal, primary.Addr().String(), nil
	}
	bindAddr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	listener, err = listen(ctx, cfg.Network, bindAddr)
	if err != nil {
		return nil, "", "", fmt.Errorf("listen web monitor on %s: %w", bindAddr, err)
	}
	return listener, cfg.Mode, listener.Addr().String(), nil
}

// listen binds one daemon TCP listener using the startup context.
func listen(ctx context.Context, network, addr string) (*net.TCPListener, error) {
	var cfg net.ListenConfig
	listener, err := cfg.Listen(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return listener.(*net.TCPListener), nil
}

// Addr returns the actual listener authority, including its assigned port.
func (s *Service) Addr() string {
	return s.listener.Addr().String()
}

// WebAddr returns the actual authority serving the web monitor.
func (s *Service) WebAddr() string {
	return s.webAddr
}

// WebMode returns the active web monitor access mode ("local" or "lan").
func (s *Service) WebMode() string {
	return s.webMode
}

// Serve handles requests until cancellation or a listener failure, then drains before closing storage.
func (s *Service) Serve(ctx context.Context) error {
	admission, cancelAdmission := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelAdmission()
	s.quota.Start()
	transport := newHTTPRuntime(admission, s.http, reloadReplyTimeout)
	served := make(chan error, 1)
	go func() { served <- transport.server.Serve(s.listener) }()

	var (
		webTransport *httpRuntime
		webServed    chan error
	)
	if s.webListener != nil {
		webTransport = newHTTPRuntime(admission, s.webHandler, reloadReplyTimeout)
		webServed = make(chan error, 1)
		go func() { webServed <- webTransport.server.Serve(s.webListener) }()
	}

	var (
		primaryServeErr, webServeErr, resumeErr error
		backgroundWG                            sync.WaitGroup
	)
	// A recovering managed client can immediately contact this daemon for its tool inventory.
	select {
	case <-transport.serving:
		resumeErr = s.executor.ResumeChats(admission)
		if resumeErr == nil {
			s.memory.Start(admission)
			backgroundWG.Go(func() { s.taskLifecycle.RunAutoArchive(admission) })
		}
	case primaryServeErr = <-served:
		served = nil
	}
	if resumeErr == nil && served != nil {
		select {
		case <-ctx.Done():
		case primaryServeErr = <-served:
			served = nil
		case webServeErr = <-webServed:
			webServed = nil
		}
	}
	serveErr := errors.Join(resumeErr, ignoreServerClosed(primaryServeErr), ignoreServerClosed(webServeErr))
	shutdownCtx := context.WithoutCancel(ctx)
	if serveErr != nil {
		slog.WarnContext(shutdownCtx, daemonShuttingDown, "error", serveErr)
	} else {
		slog.InfoContext(shutdownCtx, daemonShuttingDown)
	}
	s.daemon.CloseReloadAdmission()
	s.quota.BeginShutdown()
	s.chatTitles.BeginShutdown()
	s.suggestions.BeginShutdown()
	s.workspaces.BeginShutdown()
	s.terminals.BeginShutdown()
	s.mcp.BeginShutdown()
	cancelAdmission()
	closingSessions := make(chan error, 1)
	go func() { closingSessions <- s.mcp.CloseSessions() }()

	shutdownErr := shutdownTransports(ctx, shutdownTimeout, transport, webTransport)
	if served != nil {
		primaryServeErr = <-served
	}
	if webServed != nil {
		webServeErr = <-webServed
	}
	serveErr = errors.Join(resumeErr, ignoreServerClosed(primaryServeErr), ignoreServerClosed(webServeErr))

	sessionErr := errors.Join(<-closingSessions, s.mcp.CloseSessions())
	s.mcp.Drain()
	terminalErr := s.terminals.Close(shutdownCtx)
	// Admitted checkout and auto-archive drains still need the execution service and SQLite after HTTP closes.
	workspaceErr := s.workspaces.Close(shutdownCtx)
	backgroundWG.Wait()
	liveWorkspaceErr := s.liveWorkspace.Close()
	s.daemon.BeginShutdown()
	daemonErr := s.daemon.Close()
	quotaDrainCtx, cancelQuotaDrain := context.WithTimeout(shutdownCtx, shutdownTimeout)
	defer cancelQuotaDrain()
	quotaErr := s.quota.Close(quotaDrainCtx)
	s.chatTitles.Close()
	s.suggestions.Close()
	memoryErr := s.memory.Close(shutdownCtx)
	s.memoryHTTP.CloseIdleConnections()
	finalErr := errors.Join(
		serveErr,
		shutdownErr,
		sessionErr,
		terminalErr,
		workspaceErr,
		liveWorkspaceErr,
		daemonErr,
		quotaErr,
		memoryErr,
		s.memoryDB.Close(),
		s.db.Close(),
	)
	if finalErr != nil {
		slog.WarnContext(shutdownCtx, daemonStopped, "error", finalErr)
	} else {
		slog.InfoContext(shutdownCtx, daemonStopped)
	}
	return finalErr
}

// shutdownTransports drains the primary and optional web HTTP servers concurrently within grace.
func shutdownTransports(ctx context.Context, grace time.Duration, primary, web *httpRuntime) error {
	if web == nil {
		return primary.shutdown(ctx, grace)
	}
	var (
		primaryErr error
		webErr     error
		wg         sync.WaitGroup
	)
	wg.Go(func() { primaryErr = primary.shutdown(ctx, grace) })
	wg.Go(func() { webErr = web.shutdown(ctx, grace) })
	wg.Wait()
	return errors.Join(primaryErr, webErr)
}

// ignoreServerClosed suppresses net/http's expected shutdown sentinel while preserving real serve failures.
func ignoreServerClosed(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
