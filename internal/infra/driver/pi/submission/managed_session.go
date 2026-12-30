package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Managed Pi RPC method names, tool prefixes, and content delimiters.
const (
	getModels       = "get_available_models"
	getLevels       = "get_available_thinking_levels"
	setModel        = "set_model"
	setThinking     = "set_thinking_level"
	clearQueue      = "clear_queue"
	subfleetPrefix  = "mcp__subfleet__"
	subagentWait    = "subagent_wait"
	subagentStart   = "subagent_start"
	subagentSend    = "subagent_send"
	extensionSource = "extension"
	mcpCommand      = "mcp"
	imageBlock      = "image"
	modelSeparator  = "/"
)

// readiness carries the extension bootstrap handshake report echoed with the launch nonce.
type readiness struct {
	Type        string                 `json:"type"`         // Distinguishes typed readiness reports.
	Nonce       string                 `json:"nonce"`        // Launch-scoped nonce authenticating the report.
	Tools       []string               `json:"tools"`        // Active Subfleet tool names exposed by Pi.
	Deferred    []string               `json:"deferred"`     // Deferred Subfleet tool names available via tool_search.
	PrivateWait bool                   `json:"private_wait"` // Whether the bridge retained the wait executor.
	WakeCommand string                 `json:"wake_command"` // Reserved invocation registered by the bridge.
	Selection   mo.Option[nativeState] `json:"selection"`    // Saved branch selection for inline-key restores.
}

// checkTools confirms the extension exposed the exact Subfleet tool inventory listed by the bridge.
func (r readiness) checkTools(listed []string, resumed bool) error {
	visible, deferred, err := r.partitionTools()
	if err != nil {
		return err
	}
	for _, name := range listed {
		if matchErr := r.matchListedTool(name, visible, deferred, resumed); matchErr != nil {
			return matchErr
		}
	}
	if len(visible) != 0 || len(deferred) != 0 || r.PrivateWait != slices.Contains(listed, subagentWait) {
		return fmt.Errorf(
			"unexpected Pi Subfleet inventory: tools=%v deferred=%v private_wait=%t",
			r.Tools,
			r.Deferred,
			r.PrivateWait,
		)
	}
	return nil
}

// partitionTools validates uniqueness, disjointness, and private-wait exclusion across reported tools.
func (r readiness) partitionTools() (visible, deferred map[string]bool, err error) {
	visible = make(map[string]bool, len(r.Tools))
	for _, tool := range r.Tools {
		if visible[tool] || tool == subfleetPrefix+subagentWait {
			return nil, nil, fmt.Errorf("unexpected visible managed Pi tool %s", tool)
		}
		visible[tool] = true
	}
	deferred = make(map[string]bool, len(r.Deferred))
	for _, tool := range r.Deferred {
		if deferred[tool] || visible[tool] || tool == subfleetPrefix+subagentWait {
			return nil, nil, fmt.Errorf("unexpected deferred managed Pi tool %s", tool)
		}
		deferred[tool] = true
	}
	return visible, deferred, nil
}

// matchListedTool consumes one listed bridge tool from the expected visible or deferred partition.
func (r readiness) matchListedTool(name string, visible, deferred map[string]bool, resumed bool) error {
	switch name {
	case subagentWait:
		return nil
	case subagentStart, subagentSend:
		if !r.PrivateWait {
			return fmt.Errorf("managed Pi tool %s requires private wait", name)
		}
	}
	qualified := subfleetPrefix + name
	if subfleetmcp.IsMemoryTool(name) {
		switch {
		case deferred[qualified]:
			delete(deferred, qualified)
		case resumed && visible[qualified]:
			delete(visible, qualified)
		default:
			return fmt.Errorf("managed Pi memory tool %s is not deferred", name)
		}
		return nil
	}
	if !visible[qualified] {
		return fmt.Errorf("missing managed Pi tool %s", name)
	}
	delete(visible, qualified)
	return nil
}

// startupDiagnostics collects redacted startup notices and terminal failure evidence.
// The ordered reader can report a terminal failure to the actor before Qualify
// sees readerDone. Both paths need the same startup evidence.
type startupDiagnostics struct {
	mu       sync.Mutex // Guards finished, notices, and failure.
	proof    string     // Session proof token redacted from logged diagnostics.
	finished bool       // True after Qualify finishes and consumes startup evidence.
	notices  []string   // Redacted warning/error notices observed during startup.
	failure  error      // First reader failure recorded before startup finished.
}

// Pi may truncate an HTTP error body inside a quoted header or its array.
const quotedHeaderPattern = `"(?:\\.|[^"\\])*(?:"|$)`

// Redaction patterns for HTTP error bodies and credential headers in startup notices.
var (
	noticeHTTPBody   = regexp.MustCompile(`(?m)(MCP HTTP request failed with status \d+):[^\r\n]*`)
	noticeCredential = regexp.MustCompile(`(?i)\b((?:authorization|(?:x-)?api-key)"?\s*:\s*|bearer[ \t]+)` +
		`(?:\[(?:` + quotedHeaderPattern + `|[^\]"])*(?:\]|$)|` + quotedHeaderPattern +
		`|(?:(?:bearer|basic|token|apikey)[ \t]+)?[^"\s,;}]+)`)
)

// sanitize strips the launch proof, HTTP error bodies, and credential values from diagnostic text.
func (d *startupDiagnostics) sanitize(message string) string {
	if d.proof != "" {
		message = strings.ReplaceAll(message, d.proof, redactedProof)
	}
	message = noticeHTTPBody.ReplaceAllString(message, "$1")
	return noticeCredential.ReplaceAllString(message, "${1}"+redactedProof)
}

// readerFailure records a pre-qualification reader error and attaches collected startup notices.
func (d *startupDiagnostics) readerFailure(err error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.finished {
		return err
	}
	if safe := d.sanitize(err.Error()); safe != err.Error() {
		err = errors.New(safe)
	}
	d.failure = err
	return joinDiagnostic(err, strings.Join(d.notices, "\n"))
}

// finish merges any reader failure and startup notices once, then marks diagnostics complete.
func (d *startupDiagnostics) finish(err error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	err = errors.Join(err, d.failure)
	if err != nil {
		err = joinDiagnostic(err, strings.Join(d.notices, "\n"))
	}
	d.finished, d.notices, d.failure = true, nil, nil
	return err
}

// managedSession holds per-handle readiness, diagnostics, and live capabilities.
// Only the serialized command worker updates capabilities.
type managedSession struct {
	window       atomic.Int64            // Active model capacity shared with the event reader.
	registry     nativeRegistry          // Last refreshed inventory, including non-publishable entries.
	rpc          sync.Mutex              // Serializes command ownership when Stop cancels a pending write.
	steer        atomic.Pointer[rpcCall] // Written correction observed independently of its canceled worker.
	wakeVerified atomic.Bool             // Whether the current native registry verified the reserved command.
	steering     bool                    // The selected route supports managed queue correlation.
	extension    launch.Extension        // Private bootstrap files and launch nonce.
	ready        chan readiness          // Carries the initial report and any tools registered asynchronously.
	startup      startupDiagnostics      // Redacted startup notices shared with the reader path.
	caps         chat.Capabilities       // Latest published model, image, and command capabilities.
}

// Attach installs the extension rendezvous before starting the stdout reader.
func (t *Transport) Attach(ext launch.Extension, proof string, steering bool) {
	const startupReports = 2 // Possible empty snapshot, followed by the registered inventory.
	t.managed = &managedSession{
		window:       atomic.Int64{},
		registry:     nativeRegistry{},
		rpc:          sync.Mutex{},
		steer:        atomic.Pointer[rpcCall]{},
		wakeVerified: atomic.Bool{},
		steering:     steering,
		extension:    ext,
		ready:        make(chan readiness, startupReports),
		startup: startupDiagnostics{
			mu:       sync.Mutex{},
			proof:    proof,
			finished: false,
			notices:  nil,
			failure:  nil,
		},
		caps: chat.Capabilities{},
	}
}

// Qualify requires the launch nonce, tool exposure and a verified idle session, not a test prompt.
func (t *Transport) Qualify(ctx context.Context, snapshot launch.Snapshot, open uc.ManagedOpen) error {
	return t.managed.startup.finish(t.qualify(ctx, snapshot, open))
}

// qualify waits for extension readiness, verifies tools and session state, and discovers capabilities.
func (t *Transport) qualify(ctx context.Context, snapshot launch.Snapshot, open uc.ManagedOpen) error {
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	report, err := t.awaitReadiness(ctx, open)
	if err != nil {
		return err
	}
	state, err := t.idle(ctx)
	if err != nil {
		return err
	}
	if req := open.Request; req.BackendID != "" {
		err = state.validate(req.BackendID, req.PhysicalCWD, t.process.LaunchedAt)
	} else {
		err = state.validateFresh(snapshot)
	}
	if err != nil {
		return err
	}
	// Only change a verified continuation. Pi has already bound any inline key
	// to the launch provider; the normal RPC setters never carry it.
	if saved, ok := report.Selection.Get(); ok && open.Request.BackendID != "" &&
		saved.selection() != state.selection() {
		return t.applySelection(ctx, state, saved.selection())
	}
	if err = t.discover(ctx, state); err == nil {
		t.refreshUsage(ctx)
	}
	return err
}

// awaitReadiness checks the extension's initial inventory against the first bound tools/list response.
func (t *Transport) awaitReadiness(ctx context.Context, open uc.ManagedOpen) (readiness, error) {
	report, err := t.readinessReport(ctx)
	if err != nil {
		return readiness{}, err
	}
	listed, err := open.ListedTools(ctx)
	if err != nil {
		return readiness{}, fmt.Errorf("verify bound Pi bridge: %w", err)
	}
	// The first report can be empty while MCP registers authorized tools asynchronously.
	resumed := open.Request.BackendID != ""
	if len(listed) != 0 && len(report.Tools) == 0 && len(report.Deferred) == 0 && !report.PrivateWait {
		next, readErr := t.readinessReport(ctx)
		if readErr != nil {
			return readiness{}, errors.Join(report.checkTools(listed, resumed), readErr)
		}
		report = next
	}
	if inventoryErr := report.checkTools(listed, resumed); inventoryErr != nil {
		return readiness{}, inventoryErr
	}
	if report.WakeCommand == "" || report.WakeCommand != t.managed.extension.WakeCommand {
		return readiness{}, errors.New("managed Pi readiness did not confirm the launch wake command")
	}
	return report, nil
}

// readinessReport waits for a verified launch notice or termination of startup.
func (t *Transport) readinessReport(ctx context.Context) (readiness, error) {
	select {
	case report := <-t.managed.ready:
		return report, nil
	case <-t.readerDone:
		return readiness{}, errors.New("backend Pi closed before managed startup")
	case <-ctx.Done():
		return readiness{}, fmt.Errorf("wait for Pi extension and active Subfleet tools: %w", ctx.Err())
	}
}

// selection extracts the qualified model and thinking pair from native state.
func (state nativeState) selection() chat.Selection {
	return chat.Selection{
		Model:    state.Model.name(),
		Thinking: state.Thinking,
	}
}

// validateFresh confirms a new managed session has no history and matches configured overrides.
func (state nativeState) validateFresh(snapshot launch.Snapshot) error {
	if state.Messages != 0 {
		return errors.New("new Pi session already has history")
	}
	if snapshot.Model != "" && snapshot.Model != state.Model.ID && snapshot.Model != state.Model.name() ||
		snapshot.Thinking != "" && snapshot.Thinking != state.Thinking {
		return fmt.Errorf("unexpected Pi model or thinking: %s / %s", state.Model.name(), state.Thinking)
	}
	return nil
}

// query decodes a correlated command response without exposing unrelated protocol payloads.
func (t *Transport) query(ctx context.Context, kind string, data any) error {
	call, err := newRPCCall(kind, "", "", "")
	if err != nil {
		return err
	}
	if err = t.request(ctx, call); err != nil {
		return fmt.Errorf("run Pi %s: %w", kind, err)
	}
	if data == nil {
		return nil
	}
	var response struct {
		Data jsontext.Value `json:"data"`
	}
	if decodeErr := json.Unmarshal(call.body, &response); decodeErr != nil {
		return decodeErr
	}
	if err = json.Unmarshal(response.Data, data); err != nil {
		return fmt.Errorf("decode Pi %s: %w", kind, err)
	}
	return nil
}

// idle queries get_state and verifies the session is persistent, idle, and matches the handle ID.
func (t *Transport) idle(ctx context.Context) (nativeState, error) {
	var state nativeState
	if err := t.query(ctx, framing.CommandGetState, &state); err != nil {
		return nativeState{}, err
	}
	switch {
	case state.ID != t.managed.extension.ID:
		return nativeState{}, fmt.Errorf("opened Pi session %q instead of %q", state.ID, t.managed.extension.ID)
	case state.Streaming || state.Compacting || state.Pending != 0:
		return nativeState{}, errors.New("managed Pi session already has active or pending work")
	case state.File == "":
		return nativeState{}, errors.New("missing persistent Pi session storage")
	case state.Model.ID == "" || state.Model.Provider == "":
		return nativeState{}, errors.New("no Pi model selected")
	}
	// A model switch must not reuse the previous capacity when the new one is unknown.
	var window int64
	if json.Unmarshal(state.Model.Window, &window) != nil {
		window = 0
	}
	t.managed.window.Store(window)
	return state, nil
}

// nativeModel describes a model entry and its input constraints as reported by Pi RPC.
type nativeModel struct {
	Window    jsontext.Value            `json:"contextWindow"`    // Optional capacity decoded outside discovery.
	Provider  string                    `json:"provider"`         // Provider name prefix.
	ID        string                    `json:"id"`               // Model identifier within the provider.
	Input     []string                  `json:"input"`            // Supported input modalities.
	Reasoning bool                      `json:"reasoning"`        // Whether the model supports thinking levels.
	Levels    map[string]jsontext.Value `json:"thinkingLevelMap"` // Per-level availability overrides.
	Limits    struct {                  // Optional provider-reported input limits.
		Images struct { // Maximum image attachment counts.
			Message int32 `json:"maxPerMessage"` // Per-message image limit.
			Request int32 `json:"maxPerRequest"` // Per-request image limit.
		} `json:"images"`
	} `json:"inputLimits"`
}

// name returns the provider-qualified model identifier.
func (m nativeModel) name() string { return m.Provider + modelSeparator + m.ID }

// thinking computes supported thinking levels for this model from its reasoning flag and level map.
// Pi reports the live levels only for the current model. Other models follow the
// native thinkingLevelMap: null disables a level; extended levels require explicit support.
func (m nativeModel) thinking() []string {
	const off, xhigh, maximum = "off", "xhigh", "max"
	if !m.Reasoning {
		return []string{off}
	}
	const minimal, low, medium, high = "minimal", "low", "medium", "high"
	all := []string{off, minimal, low, medium, high, xhigh, maximum}
	levels := make([]string, 0, len(all))
	for _, level := range all {
		v, ok := m.Levels[level]
		if v.Kind() == jsontext.KindNull || !ok && (level == xhigh || level == maximum) {
			continue
		}
		levels = append(levels, level)
	}
	return levels
}

// imageLimits projects image support and any positive count ceilings reported by Pi.
func (m nativeModel) imageLimits() chat.ImageLimits {
	if !slices.Contains(m.Input, imageBlock) {
		return chat.ImageLimits{}
	}
	limits := m.Limits.Images
	return chat.ImageLimits{
		Supported:     true,
		MaxPerMessage: mo.TupleToOption(limits.Message, limits.Message > 0),
		MaxPerRequest: mo.TupleToOption(limits.Request, limits.Request > 0),
	}
}

// discover queries available models, thinking levels, and commands and publishes changes.
func (t *Transport) discover(ctx context.Context, state nativeState) error {
	var registry nativeRegistry
	// The three replies populate distinct fields of one live inventory.
	for _, kind := range []string{getModels, getLevels} {
		if err := t.query(ctx, kind, &registry); err != nil {
			if _, unsupported := errors.AsType[uc.RefusalError](err); !unsupported {
				return err
			}
		}
	}
	if err := t.discoverCommands(ctx, &registry); err != nil {
		return err
	}
	if registry.Models != nil && !slices.ContainsFunc(registry.Models, func(m nativeModel) bool {
		return m.name() == state.Model.name()
	}) {
		return fmt.Errorf("selected Pi model %s is unavailable", state.Model.name())
	}
	t.managed.registry = registry
	caps := registry.capabilities(state, t.managed.caps.Revision+1, t.managed.extension.WakeCommand)
	caps.Steer = t.managed.steering
	caps.SteerImages = caps.Steer && caps.Images[state.Model.name()].Supported
	return t.replace(ctx, caps)
}

// discoverCommands verifies the only native command that the driver may invoke privately.
func (t *Transport) discoverCommands(ctx context.Context, registry *nativeRegistry) error {
	err := t.query(ctx, framing.CommandGetCommands, registry)
	if err == nil {
		err = registry.verifyWake(t.managed.extension.WakeCommand)
	}
	t.managed.wakeVerified.Store(err == nil)
	return err
}

// replace publishes a CapabilitiesChanged event only when effective capabilities differ.
func (t *Transport) replace(ctx context.Context, caps chat.Capabilities) error {
	previous := t.managed.caps
	if previous.Steer == caps.Steer && previous.SteerImages == caps.SteerImages &&
		previous.Effective == caps.Effective && maps.Equal(previous.Images, caps.Images) &&
		slices.Equal(previous.Commands, caps.Commands) &&
		slices.EqualFunc(previous.Models, caps.Models, func(a, b chat.Model) bool {
			return a.Name == b.Name && a.ModelOnly == b.ModelOnly && slices.Equal(a.Thinking, b.Thinking)
		}) {
		return nil
	}
	event := uc.NewBarrierEvent(uc.CapabilitiesChanged, t.epoch)
	event.Capabilities = caps
	if err := event.Publish(ctx, t.events); err != nil {
		return err
	}
	t.managed.caps = caps
	return nil
}

// SelectSettings always reads back the effective pair, including after a partial change or refusal.
func (t *Transport) SelectSettings(ctx context.Context, choice chat.Selection) error {
	ctx, cancel := context.WithTimeout(ctx, framing.AckTimeout)
	defer cancel()
	before, err := t.idle(ctx)
	if err != nil {
		return err
	}
	if discoveryErr := t.discover(ctx, before); discoveryErr != nil {
		return discoveryErr
	}
	if !t.managed.caps.Supports(choice) {
		return errors.New("unsupported Pi selection")
	}
	return t.applySelection(ctx, before, choice)
}

// applySelection updates model and thinking over RPC, then re-reads and publishes effective state.
func (t *Transport) applySelection(ctx context.Context, before nativeState, choice chat.Selection) error {
	var err error
	if before.Model.name() != choice.Model {
		call, e := newRPCCall(setModel, "", "", "")
		if e != nil {
			return e
		}
		call.command.Provider, call.command.ModelID, _ = strings.Cut(choice.Model, modelSeparator)
		err = t.request(ctx, call)
	}
	if err == nil && before.selection() != choice {
		call, e := newRPCCall(setThinking, "", "", "")
		if e != nil {
			return e
		}
		call.command.Level = choice.Thinking
		err = t.request(ctx, call)
	}
	after, readErr := t.idle(ctx)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	if after.selection() != choice {
		err = errors.Join(err, fmt.Errorf("effective Pi selection %s / %s instead of %s / %s",
			after.Model.name(), after.Thinking, choice.Model, choice.Thinking))
	}
	err = errors.Join(err, t.discover(ctx, after))
	t.refreshUsage(ctx)
	return err
}
