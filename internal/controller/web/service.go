package web

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// HTTP header, path prefix, and streaming timing constants for the Web Monitor server.
const (
	cspHeader = "Content-Security-Policy"
	// Allow local diagram rendering with WebAssembly and blob workers without enabling JavaScript eval.
	cspValue = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; " +
		"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; " +
		"connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"
	contentTypeOptsHdr    = "X-Content-Type-Options"
	contentTypeOptsVal    = "nosniff"
	referrerPolicyHdr     = "Referrer-Policy"
	referrerPolicyVal     = "no-referrer"
	cacheControlHeader    = "Cache-Control"
	cacheNoStore          = "no-store"
	contentTypeHeader     = "Content-Type"
	jsonMedia             = "application/json"
	apiPrefix             = "/api"
	apiSlashPrefix        = "/api/"
	mcpPrefix             = "/mcp"
	mcpSlashPrefix        = "/mcp/"
	healthPrefix          = "/health"
	healthSlashPrefix     = "/health/"
	terminalSocketPattern = "GET /api/v1/web/terminals/{id}/ws"
	streamPattern         = "GET /api/v1/web/stream"
	defaultKeepAlive      = 15 * time.Second
	defaultWriteTimeout   = 2 * time.Second
)

// Service serves the Web Monitor SPA, Web REST endpoints, reload endpoint, and unified SSE stream.
type Service struct {
	apiMux        *http.ServeMux
	monitor       MonitorUsecase
	monitorDemand MonitorDemandUsecase
	memory        MemoryUsecase
	settings      SettingsUsecase
	quota         QuotaUsecase
	workbench     WorkbenchUsecase
	lifecycle     LifecycleUsecase
	projects      ProjectUsecase
	projectGroups ProjectGroupUsecase
	suggestions   PromptSuggestionUsecase
	chatTitles    ChatTitleUsecase
	workStages    WorkStageUsecase
	reviewer      ReviewUsecase
	gitOps        GitOpsUsecase
	navigation    CodeNavigationUsecase
	files         FileUsecase
	fileBrowser   FileBrowserUsecase
	terminals     TerminalUsecase
	reloader      ReloadUsecase
	assets        fs.FS
	// keepAliveInterval sets the pause between SSE keepalive comments.
	keepAliveInterval time.Duration
	// writeTimeout bounds each SSE frame write and flush.
	writeTimeout time.Duration
}

// Compile-time checks that Service satisfies http.Handler and the generated server interface.
var (
	_ http.Handler                 = (*Service)(nil)
	_ webapi.StrictServerInterface = (*Service)(nil)
)

// New builds the Web Monitor HTTP controller using the embedded SPA bundle.
func New(
	monitor MonitorUsecase,
	files FileUsecase,
	reloader ReloadUsecase,
	workbench WorkbenchUsecase,
	reviewer ReviewUsecase,
	lifecycle LifecycleUsecase,
	projects ProjectUsecase,
	workStages WorkStageUsecase,
	fileBrowser FileBrowserUsecase,
	memory MemoryUsecase,
	settings SettingsUsecase,
	gitOps GitOpsUsecase,
	terminals TerminalUsecase,
	monitorDemand MonitorDemandUsecase,
	quota QuotaUsecase,
	projectGroups ProjectGroupUsecase,
	chatTitles ChatTitleUsecase,
	suggestions PromptSuggestionUsecase,
	navigation CodeNavigationUsecase,
) *Service {
	sub, err := fs.Sub(embeddedDist, distDirName)
	if err != nil {
		// Embedded dist/ directory is verified at compile time via //go:embed dist.
		panic(err)
	}
	return newWithAssets(
		monitor,
		files,
		reloader,
		workbench,
		reviewer,
		lifecycle,
		projects,
		workStages,
		fileBrowser,
		memory,
		settings,
		gitOps,
		sub,
		terminals,
		monitorDemand,
		quota,
		projectGroups,
		chatTitles,
		suggestions,
		navigation,
	)
}

// newWithAssets constructs a Service backed by the supplied SPA filesystem.
func newWithAssets(
	monitor MonitorUsecase,
	files FileUsecase,
	reloader ReloadUsecase,
	workbench WorkbenchUsecase,
	reviewer ReviewUsecase,
	lifecycle LifecycleUsecase,
	projects ProjectUsecase,
	workStages WorkStageUsecase,
	fileBrowser FileBrowserUsecase,
	memory MemoryUsecase,
	settings SettingsUsecase,
	gitOps GitOpsUsecase,
	assets fs.FS,
	terminals TerminalUsecase,
	monitorDemand MonitorDemandUsecase,
	quota QuotaUsecase,
	projectGroups ProjectGroupUsecase,
	chatTitles ChatTitleUsecase,
	suggestions PromptSuggestionUsecase,
	navigation CodeNavigationUsecase,
) *Service {
	index, err := fs.Stat(assets, indexFileName)
	if err != nil {
		panic(fmt.Errorf("read embedded %s: %w", indexFileName, err))
	}
	if index.IsDir() {
		panic(fmt.Errorf("embedded %s is a directory", indexFileName))
	}
	apiMux := http.NewServeMux()
	s := &Service{
		apiMux:            apiMux,
		monitor:           monitor,
		monitorDemand:     monitorDemand,
		memory:            memory,
		settings:          settings,
		quota:             quota,
		gitOps:            gitOps,
		workbench:         workbench,
		lifecycle:         lifecycle,
		projects:          projects,
		projectGroups:     projectGroups,
		suggestions:       suggestions,
		chatTitles:        chatTitles,
		workStages:        workStages,
		reviewer:          reviewer,
		files:             files,
		navigation:        navigation,
		fileBrowser:       fileBrowser,
		terminals:         terminals,
		reloader:          reloader,
		assets:            assets,
		keepAliveInterval: defaultKeepAlive,
		writeTimeout:      defaultWriteTimeout,
	}
	apiMux.HandleFunc(fileContentPattern, s.serveWebFileContent)
	apiMux.HandleFunc(filePreviewPattern, s.serveWebFilePreview)
	apiMux.HandleFunc(streamPattern, s.serveStream)
	apiMux.HandleFunc(terminalSocketPattern, s.serveTerminalSocket)
	apiMux.HandleFunc(worktreeOperationOutputPattern, s.serveWorktreeOperationOutput)
	// The generated message and correction routes share multipart validation before strict decoding.
	strict := webapi.NewStrictHandlerWithOptions(s, nil, webapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  writeBindingError,
		ResponseErrorHandlerFunc: nil,
	})
	webapi.HandlerWithOptions(strict, webapi.StdHTTPServerOptions{
		BaseURL:    "",
		BaseRouter: apiMux,
		Middlewares: []webapi.MiddlewareFunc{
			newJSONCompressor(),
			validateMultipart,
			limitMonitorDemand,
			validateSaveBody,
		},
		ErrorHandlerFunc: writeBindingError,
	})
	return s
}

// ServeHTTP applies security headers and splits API, blocked daemon paths, and embedded static/SPA routes.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(cspHeader, cspValue)
	w.Header().Set(contentTypeOptsHdr, contentTypeOptsVal)
	w.Header().Set(referrerPolicyHdr, referrerPolicyVal)

	cleanPath := path.Clean("/" + r.URL.Path)
	switch {
	case cleanPath == apiPrefix || strings.HasPrefix(cleanPath, apiSlashPrefix):
		w.Header().Set(cacheControlHeader, cacheNoStore)
		if tail, ok := strings.CutPrefix(r.URL.EscapedPath(), filePrefix); ok {
			w = fileWriter{
				ResponseWriter: w,
				head:           r.Method == http.MethodHead,
			}
			// ServeMux would redirect these segments before the file routes could validate them.
			if token, _, _ := strings.Cut(tail, "/"); token == "." || token == ".." {
				writeFileError(w, r, ErrFileGrantInvalid)
				return
			}
			if tail == "" || tail == fileContentSuffix || tail == filePreviewSuffix {
				writeWebError(r.Context(), w, http.StatusBadRequest, errMissingToken)
				return
			}
		}
		if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
			writeWebError(r.Context(), w, http.StatusBadRequest, err)
			return
		}
		s.apiMux.ServeHTTP(w, r)

	case cleanPath == mcpPrefix || strings.HasPrefix(cleanPath, mcpSlashPrefix) ||
		cleanPath == healthPrefix || strings.HasPrefix(cleanPath, healthSlashPrefix):
		http.NotFound(w, r)

	default:
		s.serveStaticOrSPA(w, r, cleanPath)
	}
}

// writeBindingError responds with HTTP 400 when generated request parameter binding fails.
func writeBindingError(w http.ResponseWriter, r *http.Request, err error) {
	writeWebError(r.Context(), w, http.StatusBadRequest, err)
}

// writeWebError writes a JSON ErrorDetail payload with the given HTTP status code.
func writeWebError(ctx context.Context, w http.ResponseWriter, status int, err error) {
	const writeErrMsg = "write Web Monitor HTTP error"
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(status)
	if writeErr := json.MarshalWrite(w, webapi.ErrorDetail{Error: err.Error()}); writeErr != nil {
		slog.ErrorContext(ctx, writeErrMsg, "error", writeErr)
	}
}
