package antigravity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
)

// Tool prefix, permission kind, metadata key, and diagnostic templates for permission decisions.
const (
	interactionToolPrefix = "interaction_"
	permissionAllowOnce   = "allow_once"
	securityWarningKey    = "agy.security.warning"

	interactionDiagPrefix       = "Antigravity user question canceled (non-interactive ACP session)"
	interactionDiagTitleFormat  = "%s: %s"
	interactionDiagOptsFormat   = "%s [options: %s]"
	interactionDiagNoTitleValue = "unspecified prompt"
)

// resolvePermission cancels interaction_* questions with a diagnostic and otherwise picks a safe allow_once option.
func resolvePermission(req requests.PermissionRequest) requests.PermissionDecision {
	if strings.HasPrefix(req.ToolCall.ToolCallID, interactionToolPrefix) {
		return requests.PermissionDecision{
			OptionID:   "",
			Diagnostic: formatInteractionDiagnostic(req),
		}
	}
	if optID := firstSafeOption(req.Options, permissionAllowOnce); optID != "" {
		return requests.PermissionDecision{
			OptionID:   optID,
			Diagnostic: "",
		}
	}
	return requests.PermissionDecision{
		OptionID:   "",
		Diagnostic: "",
	}
}

// firstSafeOption returns the first non-empty optionId of kind without an agy.security.warning annotation.
func firstSafeOption(options []requests.PermissionOption, kind string) string {
	for _, opt := range options {
		if opt.Kind != kind || opt.OptionID == "" {
			continue
		}
		if hasSecurityWarning(opt.Meta) {
			continue
		}
		return opt.OptionID
	}
	return ""
}

// hasSecurityWarning reports whether option _meta carries a non-null, non-false agy.security.warning entry.
func hasSecurityWarning(raw jsontext.Value) bool {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return false
	}
	var meta map[string]jsontext.Value
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	val, ok := meta[securityWarningKey]
	if !ok || len(val) == 0 {
		return false
	}
	kind := val.Kind()
	return kind != jsontext.KindNull && kind != jsontext.KindFalse
}

// formatInteractionDiagnostic builds a concise persisted diagnostic summarizing an intercepted user question.
func formatInteractionDiagnostic(req requests.PermissionRequest) string {
	title := strings.TrimSpace(req.ToolCall.Title)
	if title == "" {
		title = interactionDiagNoTitleValue
	}
	msg := fmt.Sprintf(interactionDiagTitleFormat, interactionDiagPrefix, title)
	labels := make([]string, 0, len(req.Options))
	for _, opt := range req.Options {
		label := strings.TrimSpace(opt.Name)
		if label == "" {
			label = strings.TrimSpace(opt.OptionID)
		}
		if label != "" {
			labels = append(labels, label)
		}
	}
	if len(labels) > 0 {
		msg = fmt.Sprintf(interactionDiagOptsFormat, msg, strings.Join(labels, ", "))
	}
	return msg
}
