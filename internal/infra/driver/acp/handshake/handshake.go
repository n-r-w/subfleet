// Package handshake implements ACP initialize, session/new, session/resume, session/load, and option controls.
package handshake

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
)

// Standard ACP config option categories and client metadata.
const (
	CategoryModel        = "model"
	CategoryThoughtLevel = "thought_level"
	CategoryMode         = "mode"
	clientName           = "subfleet"
	contentTypeText      = "text"
	systemPromptAppend   = "append"
)

// ClientCapabilities configures the capabilities Subfleet advertises in initialize.
type ClientCapabilities struct {
	// FS declares headless filesystem access capabilities.
	FS FSCapabilities `json:"fs"`
	// Terminal declares whether the client exposes terminal execution.
	Terminal bool `json:"terminal"`
}

// FSCapabilities advertises headless filesystem capabilities (disabled for Subfleet).
type FSCapabilities struct {
	// ReadTextFile declares whether the client serves fs/read_text_file requests.
	ReadTextFile bool `json:"readTextFile"`
	// WriteTextFile declares whether the client serves fs/write_text_file requests.
	WriteTextFile bool `json:"writeTextFile"`
}

// HeadlessCapabilities returns the default safe headless client capabilities.
func HeadlessCapabilities() ClientCapabilities {
	return ClientCapabilities{
		FS: FSCapabilities{
			ReadTextFile:  false,
			WriteTextFile: false,
		},
		Terminal: false,
	}
}

// AgentCapabilities captures the negotiated agent capabilities returned by initialize.
type AgentCapabilities struct {
	// Images reports whether prompt requests accept image content blocks.
	Images bool
	// LoadSession reports whether session/load is supported.
	LoadSession bool
	// SupportsResume reports whether session/resume is advertised.
	SupportsResume bool
	// NativeSystemPrompt reports whether top-level systemPrompt is advertised.
	NativeSystemPrompt bool
	// Meta preserves vendor-extended agentCapabilities._meta JSON.
	Meta jsontext.Value
}

// ConfigOption describes one advertised ACP session configuration option.
type ConfigOption struct {
	// Type identifies the option control kind (for example, "select").
	Type string `json:"type"`
	// Options lists allowed choices or choice groups for select options.
	Options []Choice `json:"options"`
	// ID is the peer-defined option identifier passed to session/set_config_option.
	ID string `json:"id"`
	// Category is the standard ACP option category such as model or thought_level.
	Category string `json:"category"`
	// CurrentValue is the option value currently active in the session.
	CurrentValue string `json:"currentValue"`
}

// Choice represents a select value or a group of select values.
type Choice struct {
	// Value is the selectable option value, empty for group headers.
	Value string `json:"value"`
	// Options holds nested choices when this entry represents a group.
	Options []Choice `json:"options"`
}

// SystemPromptAppend encodes the standard ACP v1 top-level systemPrompt append payload.
type SystemPromptAppend struct {
	// Mode selects the system prompt merge mode ("append").
	Mode string `json:"mode"`
	// Content carries the text blocks appended to the agent's system prompt.
	Content []SystemPromptBlock `json:"content"`
}

// SystemPromptBlock represents one text block in a standard ACP systemPrompt payload.
type SystemPromptBlock struct {
	// Type is the ACP content block discriminator ("text").
	Type string `json:"type"`
	// Text is the instruction text content.
	Text string `json:"text"`
}

// NewSystemPromptAppend constructs a standard ACP v1 systemPrompt append payload from instructions.
func NewSystemPromptAppend(instructions string) *SystemPromptAppend {
	if instructions == "" {
		return nil
	}
	return &SystemPromptAppend{
		Mode: systemPromptAppend,
		Content: []SystemPromptBlock{{
			Type: contentTypeText,
			Text: instructions,
		}},
	}
}

// SessionResult holds the session identifier and advertised options returned on open or resume.
type SessionResult struct {
	// SessionID is the active ACP session identifier.
	SessionID string
	// ConfigOptions lists the session configuration options returned by the peer.
	ConfigOptions []ConfigOption
	// HasConfigOptions reports whether the peer returned at least one config option.
	HasConfigOptions bool
}

// CallFunc sends one JSON-RPC request and waits for its correlated response under ctx.
type CallFunc func(ctx context.Context, method string, params any) (jsontext.Value, error)

// initializeParams is the wire payload for ACP initialize.
type initializeParams struct {
	// ProtocolVersion is the ACP protocol version requested by Subfleet.
	ProtocolVersion int `json:"protocolVersion"`
	// ClientInfo identifies Subfleet name and build version.
	ClientInfo clientInfo `json:"clientInfo"`
	// ClientCapabilities declares Subfleet's supported client features.
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
}

// clientInfo identifies Subfleet during ACP initialize.
type clientInfo struct {
	// Name is the client application identifier.
	Name string `json:"name"`
	// Version is the running client build version string.
	Version string `json:"version"`
}

// initializeResult decodes the ACP initialize response.
type initializeResult struct {
	// ProtocolVersion is the ACP protocol version negotiated by the agent.
	ProtocolVersion int `json:"protocolVersion"`
	// AgentCapabilities carries the agent's advertised capabilities.
	AgentCapabilities rawAgentCapability `json:"agentCapabilities"`
}

// rawAgentCapability decodes standard and vendor-extended agentCapabilities.
type rawAgentCapability struct {
	// Prompt holds prompt input capability flags.
	Prompt struct {
		// Image reports whether image blocks are accepted in prompts.
		Image bool `json:"image"`
	} `json:"promptCapabilities"`
	// LoadSession reports whether session/load is supported.
	LoadSession bool `json:"loadSession"`
	// SessionCapabilities holds raw JSON session capability descriptors.
	SessionCapabilities jsontext.Value `json:"sessionCapabilities"`
	// Meta holds raw vendor-extended capability metadata.
	Meta jsontext.Value `json:"_meta"`
}

// sessionCapabilitiesBody decodes standard sessionCapabilities fields.
type sessionCapabilitiesBody struct {
	// Resume holds the session/resume capability descriptor if advertised.
	Resume jsontext.Value `json:"resume"`
	// SystemPrompt holds the systemPrompt capability descriptor if advertised.
	SystemPrompt jsontext.Value `json:"systemPrompt"`
}

// Initialize performs the ACP initialize handshake and validates protocolVersion == 1.
func Initialize(
	ctx context.Context, call CallFunc, clientVersion string, caps ClientCapabilities,
) (AgentCapabilities, error) {
	raw, err := call(ctx, framing.MethodInitialize, initializeParams{
		ProtocolVersion: framing.ProtocolVersion,
		ClientInfo: clientInfo{
			Name:    clientName,
			Version: clientVersion,
		},
		ClientCapabilities: caps,
	})
	if err != nil {
		return AgentCapabilities{}, err
	}
	var res initializeResult
	if err = json.Unmarshal(raw, &res); err != nil {
		return AgentCapabilities{}, fmt.Errorf("decode ACP initialize result: %w", err)
	}
	if res.ProtocolVersion != framing.ProtocolVersion {
		return AgentCapabilities{}, fmt.Errorf(
			"incompatible ACP protocolVersion %d: expected %d",
			res.ProtocolVersion,
			framing.ProtocolVersion,
		)
	}
	var sessCaps sessionCapabilitiesBody
	if len(res.AgentCapabilities.SessionCapabilities) != 0 &&
		res.AgentCapabilities.SessionCapabilities.Kind() == jsontext.KindBeginObject {
		_ = json.Unmarshal(res.AgentCapabilities.SessionCapabilities, &sessCaps)
	}
	return AgentCapabilities{
		Images:             res.AgentCapabilities.Prompt.Image,
		LoadSession:        res.AgentCapabilities.LoadSession,
		SupportsResume:     capabilityAdvertised(sessCaps.Resume),
		NativeSystemPrompt: capabilityAdvertised(sessCaps.SystemPrompt),
		Meta:               res.AgentCapabilities.Meta,
	}, nil
}

// capabilityAdvertised reports whether an ACP capability JSON field is present and enabled.
func capabilityAdvertised(raw jsontext.Value) bool {
	if len(raw) == 0 {
		return false
	}
	kind := raw.Kind()
	return kind != jsontext.KindNull && kind != jsontext.KindFalse
}

// MCPServer is the ACP stdio server registration for a single session.
type MCPServer struct {
	// Name identifies the MCP server within the ACP session.
	Name string `json:"name"`
	// Command is the executable path used to launch the stdio bridge.
	Command string `json:"command"`
	// Args are command-line arguments passed to Command.
	Args []string `json:"args"`
	// Env lists environment overrides injected into the bridge process.
	Env []Variable `json:"env"`
}

// Variable sets a process-local environment override for the stdio bridge.
type Variable struct {
	// Name is the environment variable name.
	Name string `json:"name"`
	// Value is the environment variable value.
	Value string `json:"value"`
}

// sessionNewParams is the wire payload for ACP session/new.
type sessionNewParams struct {
	// CWD is the physical working directory for the new session.
	CWD string `json:"cwd"`
	// MCPServers registers session-scoped stdio MCP servers.
	MCPServers []MCPServer `json:"mcpServers"`
	// SystemPrompt carries optional standard ACP systemPrompt append blocks.
	SystemPrompt *SystemPromptAppend `json:"systemPrompt,omitempty"`
	// Meta carries optional profile-supplied session metadata.
	Meta any `json:"_meta,omitempty"`
}

// sessionResumeParams is the wire payload for ACP session/resume and session/load.
type sessionResumeParams struct {
	// SessionID is the saved ACP session identifier to reopen.
	SessionID string `json:"sessionId"`
	// CWD is the physical working directory for the reopened session.
	CWD string `json:"cwd"`
	// MCPServers registers session-scoped stdio MCP servers.
	MCPServers []MCPServer `json:"mcpServers"`
	// SystemPrompt carries optional standard ACP systemPrompt append blocks.
	SystemPrompt *SystemPromptAppend `json:"systemPrompt,omitempty"`
	// Meta carries optional profile-supplied session metadata.
	Meta any `json:"_meta,omitempty"`
}

// rawSessionResult decodes session/new, session/resume, session/load, and set_config_option responses.
type rawSessionResult struct {
	// SessionID is the session identifier returned by the peer.
	SessionID string `json:"sessionId"`
	// ConfigOptions holds the raw JSON array of returned configuration options.
	ConfigOptions jsontext.Value `json:"configOptions"`
}

// OpenSession sends session/new and validates that a non-empty sessionId is returned.
func OpenSession(
	ctx context.Context, call CallFunc, physicalCWD string, systemPrompt *SystemPromptAppend, meta any,
	servers ...MCPServer,
) (SessionResult, error) {
	raw, err := call(ctx, framing.MethodSessionNew, sessionNewParams{
		CWD:          physicalCWD,
		MCPServers:   servers,
		SystemPrompt: systemPrompt,
		Meta:         meta,
	})
	if err != nil {
		return SessionResult{}, err
	}
	var res rawSessionResult
	if err = json.Unmarshal(raw, &res); err != nil {
		return SessionResult{}, fmt.Errorf("decode ACP session/new result: %w", err)
	}
	if res.SessionID == "" {
		return SessionResult{}, errors.New("ACP session/new returned empty sessionId")
	}
	opts, _ := decodeConfigOptions(res.ConfigOptions)
	return SessionResult{
		SessionID:        res.SessionID,
		ConfigOptions:    opts,
		HasConfigOptions: len(opts) > 0,
	}, nil
}

// ResumeSession reopens a saved ACP session using session/resume or session/load with replay suppression.
func ResumeSession(
	ctx context.Context,
	call CallFunc,
	savedID, physicalCWD string,
	systemPrompt *SystemPromptAppend,
	meta any,
	caps AgentCapabilities,
	preferResume bool,
	suppressReplay func(bool),
	servers ...MCPServer,
) (SessionResult, error) {
	params := sessionResumeParams{
		SessionID:    savedID,
		CWD:          physicalCWD,
		MCPServers:   servers,
		SystemPrompt: systemPrompt,
		Meta:         meta,
	}
	if caps.SupportsResume || preferResume {
		raw, err := call(ctx, framing.MethodSessionResume, params)
		if err == nil {
			return validateResumedSession(raw, savedID, framing.MethodSessionResume)
		}
		if !caps.LoadSession || !isMethodNotFound(err) {
			return SessionResult{}, err
		}
	}
	if !caps.LoadSession {
		return SessionResult{}, errors.New("ACP agent supports neither session/resume nor session/load")
	}
	if suppressReplay != nil {
		suppressReplay(true)
		defer suppressReplay(false)
	}
	raw, err := call(ctx, framing.MethodSessionLoad, params)
	if err != nil {
		return SessionResult{}, err
	}
	return validateResumedSession(raw, savedID, framing.MethodSessionLoad)
}

// validateResumedSession decodes a resume/load response and verifies sessionId consistency.
func validateResumedSession(raw jsontext.Value, savedID, method string) (SessionResult, error) {
	var res rawSessionResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return SessionResult{}, fmt.Errorf("decode ACP %s result: %w", method, err)
	}
	if res.SessionID != "" && res.SessionID != savedID {
		return SessionResult{}, fmt.Errorf(
			"ACP %s returned sessionId %q, expected %q",
			method,
			res.SessionID,
			savedID,
		)
	}
	opts, _ := decodeConfigOptions(res.ConfigOptions)
	return SessionResult{
		SessionID:        savedID,
		ConfigOptions:    opts,
		HasConfigOptions: len(opts) > 0,
	}, nil
}

// decodeConfigOptions decodes configOptions and reports whether the array field was explicitly present.
func decodeConfigOptions(raw jsontext.Value) ([]ConfigOption, bool) {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginArray {
		return nil, false
	}
	var opts []ConfigOption
	if err := json.Unmarshal(raw, &opts); err != nil {
		return nil, false
	}
	return opts, true
}

// isMethodNotFound reports whether an RPC error carries JSON-RPC -32601.
func isMethodNotFound(err error) bool {
	if rpcErr, ok := errors.AsType[framing.RPCError](err); ok && rpcErr.Code != nil {
		return *rpcErr.Code == framing.MethodNotFoundCode
	}
	return false
}

// setConfigOptionParams is the wire payload for ACP session/set_config_option.
type setConfigOptionParams struct {
	// SessionID targets the active ACP session.
	SessionID string `json:"sessionId"`
	// ConfigID identifies the configOption to update.
	ConfigID string `json:"configId"`
	// Value is the desired option value.
	Value string `json:"value"`
}

// setModelParams is the legacy wire payload for ACP session/set_model.
type setModelParams struct {
	// SessionID targets the active ACP session.
	SessionID string `json:"sessionId"`
	// ModelID identifies the model to select.
	ModelID string `json:"modelId"`
}

// setModeParams is the legacy wire payload for ACP session/set_mode.
type setModeParams struct {
	// SessionID targets the active ACP session.
	SessionID string `json:"sessionId"`
	// ModeID identifies the mode to select.
	ModeID string `json:"modeId"`
}

// ApplyOptions applies model, thinking, and mode selections while refreshing configOptions after each update.
func ApplyOptions(
	ctx context.Context,
	call CallFunc,
	sessionID string,
	options []ConfigOption,
	hasConfigOptions bool,
	model, thinking, mode string,
	fallbackIDs map[string][]string,
) error {
	current := options
	if model != "" {
		next, err := applyModel(ctx, call, sessionID, current, hasConfigOptions, model, fallbackIDs[CategoryModel])
		if err != nil {
			return err
		}
		current = next
	}
	if thinking != "" {
		next, err := applyThinking(ctx, call, sessionID, current, thinking, fallbackIDs[CategoryThoughtLevel])
		if err != nil {
			return err
		}
		current = next
	}
	if mode != "" {
		if _, err := applyMode(
			ctx, call, sessionID, current, hasConfigOptions, mode, fallbackIDs[CategoryMode],
		); err != nil {
			return err
		}
	}
	return nil
}

// applyModel selects a model via category-first configOptions or legacy session/set_model when absent.
func applyModel(
	ctx context.Context,
	call CallFunc,
	sessionID string,
	options []ConfigOption,
	hasConfigOptions bool,
	model string,
	extraFallbackIDs []string,
) ([]ConfigOption, error) {
	if opt, ok := findOption(options, CategoryModel, CategoryModel, extraFallbackIDs...); ok {
		return setConfigOption(ctx, call, sessionID, options, opt.ID, model)
	}
	if hasConfigOptions {
		return options, fmt.Errorf("ACP session does not offer a way to select model %q", model)
	}
	_, err := call(ctx, framing.MethodSessionSetModel, setModelParams{
		SessionID: sessionID,
		ModelID:   model,
	})
	return options, err
}

// applyThinking selects a reasoning/thinking level via category-first configOptions.
func applyThinking(
	ctx context.Context,
	call CallFunc,
	sessionID string,
	options []ConfigOption,
	thinking string,
	extraFallbackIDs []string,
) ([]ConfigOption, error) {
	opt, ok := findOption(options, CategoryThoughtLevel, CategoryThoughtLevel, extraFallbackIDs...)
	if !ok {
		return options, nil
	}
	return setConfigOption(ctx, call, sessionID, options, opt.ID, thinking)
}

// applyMode selects a mode via category-first configOptions or legacy session/set_mode when absent.
func applyMode(
	ctx context.Context,
	call CallFunc,
	sessionID string,
	options []ConfigOption,
	hasConfigOptions bool,
	mode string,
	extraFallbackIDs []string,
) ([]ConfigOption, error) {
	if opt, ok := findOption(options, CategoryMode, CategoryMode, extraFallbackIDs...); ok {
		return setConfigOption(ctx, call, sessionID, options, opt.ID, mode)
	}
	if hasConfigOptions {
		return options, nil
	}
	_, err := call(ctx, framing.MethodSessionSetMode, setModeParams{
		SessionID: sessionID,
		ModeID:    mode,
	})
	return options, err
}

// setConfigOption writes session/set_config_option and refreshes configOptions if returned by the peer.
func setConfigOption(
	ctx context.Context, call CallFunc, sessionID string, current []ConfigOption, configID, value string,
) ([]ConfigOption, error) {
	raw, err := call(ctx, framing.MethodSessionSetConfigOpt, setConfigOptionParams{
		SessionID: sessionID,
		ConfigID:  configID,
		Value:     value,
	})
	if err != nil {
		return current, err
	}
	var res rawSessionResult
	if json.Unmarshal(raw, &res) == nil {
		if refreshed, ok := decodeConfigOptions(res.ConfigOptions); ok {
			return refreshed, nil
		}
	}
	return current, nil
}

// findOption matches a configOption by standard category first, then by standard or extra fallback IDs.
func findOption(options []ConfigOption, category, defaultID string, extraIDs ...string) (ConfigOption, bool) {
	for _, opt := range options {
		if opt.Category == category && opt.ID != "" {
			return opt, true
		}
	}
	for _, opt := range options {
		if opt.ID == defaultID {
			return opt, true
		}
	}
	for _, id := range extraIDs {
		for _, opt := range options {
			if opt.ID == id {
				return opt, true
			}
		}
	}
	return ConfigOption{}, false
}

// CancelNotification sends a context-bounded ACP session/cancel notification for the active session.
func CancelNotification(ctx context.Context, w io.Writer, sessionID string) error {
	type cancelParams struct {
		SessionID string `json:"sessionId"`
	}
	return framing.WriteNotification(ctx, w, framing.MethodSessionCancel, cancelParams{
		SessionID: sessionID,
	})
}
