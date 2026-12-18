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
	FS       FSCapabilities `json:"fs"`
	Terminal bool           `json:"terminal"`
}

// FSCapabilities advertises headless filesystem capabilities (disabled for Subfleet).
type FSCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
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
	Images             bool
	LoadSession        bool
	SupportsResume     bool
	NativeSystemPrompt bool
	Meta               jsontext.Value
}

// ConfigOption describes one advertised ACP session configuration option.
type ConfigOption struct {
	Type         string   `json:"type"`
	Options      []Choice `json:"options"`
	ID           string   `json:"id"`
	Category     string   `json:"category"`
	CurrentValue string   `json:"currentValue"`
}

// Choice represents a select value or a group of select values.
type Choice struct {
	Value   string   `json:"value"`
	Options []Choice `json:"options"`
}

// SystemPromptAppend encodes the standard ACP v1 top-level systemPrompt append payload.
type SystemPromptAppend struct {
	Mode    string              `json:"mode"`
	Content []SystemPromptBlock `json:"content"`
}

// SystemPromptBlock represents one text block in a standard ACP systemPrompt payload.
type SystemPromptBlock struct {
	Type string `json:"type"`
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
	SessionID        string
	ConfigOptions    []ConfigOption
	HasConfigOptions bool
}

// CallFunc sends one JSON-RPC request and waits for its correlated response under ctx.
type CallFunc func(ctx context.Context, method string, params any) (jsontext.Value, error)

// initializeParams is the wire payload for ACP initialize.
type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientInfo         clientInfo         `json:"clientInfo"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
}

// clientInfo identifies Subfleet during ACP initialize.
type clientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// initializeResult decodes the ACP initialize response.
type initializeResult struct {
	ProtocolVersion   int                `json:"protocolVersion"`
	AgentCapabilities rawAgentCapability `json:"agentCapabilities"`
}

// rawAgentCapability decodes standard and vendor-extended agentCapabilities.
type rawAgentCapability struct {
	Prompt struct {
		Image bool `json:"image"`
	} `json:"promptCapabilities"`
	LoadSession         bool           `json:"loadSession"`
	SessionCapabilities jsontext.Value `json:"sessionCapabilities"`
	Meta                jsontext.Value `json:"_meta"`
}

// sessionCapabilitiesBody decodes standard sessionCapabilities fields.
type sessionCapabilitiesBody struct {
	Resume       jsontext.Value `json:"resume"`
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
	Name    string     `json:"name"`
	Command string     `json:"command"`
	Args    []string   `json:"args"`
	Env     []Variable `json:"env"`
}

// Variable sets a process-local environment override for the stdio bridge.
type Variable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// sessionNewParams is the wire payload for ACP session/new.
type sessionNewParams struct {
	CWD          string              `json:"cwd"`
	MCPServers   []MCPServer         `json:"mcpServers"`
	SystemPrompt *SystemPromptAppend `json:"systemPrompt,omitempty"`
	Meta         any                 `json:"_meta,omitempty"`
}

// sessionResumeParams is the wire payload for ACP session/resume and session/load.
type sessionResumeParams struct {
	SessionID    string              `json:"sessionId"`
	CWD          string              `json:"cwd"`
	MCPServers   []MCPServer         `json:"mcpServers"`
	SystemPrompt *SystemPromptAppend `json:"systemPrompt,omitempty"`
	Meta         any                 `json:"_meta,omitempty"`
}

// rawSessionResult decodes session/new, session/resume, session/load, and set_config_option responses.
type rawSessionResult struct {
	SessionID     string         `json:"sessionId"`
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
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

// setModelParams is the legacy wire payload for ACP session/set_model.
type setModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

// setModeParams is the legacy wire payload for ACP session/set_mode.
type setModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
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
