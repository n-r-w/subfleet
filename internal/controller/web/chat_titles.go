package web

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	domainchattitle "github.com/n-r-w/subfleet/internal/domain/chattitle"
)

// User-facing messages for chat title generation failures formatted at the Web UI boundary.
const (
	chatTitleNoBackendMessage       = "No eligible text-generation backend is available."
	chatTitleNoBackendPrefix        = "No eligible text-generation backend is available"
	chatTitleTimedOutTemplate       = "Chat title generation timed out after %s"
	chatTitleEmptyOutputMessage     = "Title generator returned an empty title."
	chatTitleCommandFailedMessage   = "Chat title generation failed."
	chatTitleCommandFailedPrefix    = "Chat title generation failed"
	chatTitleDiagnosticSeparator    = ": "
	chatTitleDefaultTimeoutFallback = 45 * time.Second
)

// GetChatTitleStatus returns eligible chat title backends, prompt template segments, and any recent failure.
func (s *Service) GetChatTitleStatus(
	ctx context.Context, _ webapi.GetChatTitleStatusRequestObject,
) (webapi.GetChatTitleStatusResponseObject, error) {
	status := s.chatTitles.ChatTitleStatus(ctx)
	backends := make([]webapi.WebWritingBackend, 0, len(status.Backends))
	for _, backend := range status.Backends {
		backends = append(backends, webapi.WebWritingBackend{
			Name:       backend.Name,
			Available:  backend.Available,
			Diagnostic: backend.Diagnostic.ToPointer(),
		})
	}
	var lastFailure *webapi.WebChatTitleFailure
	if failure, ok := status.LastFailure.Get(); ok {
		lastFailure = &webapi.WebChatTitleFailure{
			Backend:      failure.Backend.ToPointer(),
			Error:        formatChatTitleFailure(failure),
			OccurredAtMs: failure.OccurredAt.UnixMilli(),
		}
	}
	return webapi.GetChatTitleStatus200JSONResponse{
		Backends: backends,
		PromptTemplate: webapi.WebChatTitlePromptTemplate{
			BeforeInstructions:      status.PromptTemplate.BeforeInstructions,
			AfterInstructions:       status.PromptTemplate.AfterInstructions,
			EmptyInstructionsPrompt: status.PromptTemplate.EmptyInstructionsPrompt,
			ProjectPlaceholder:      status.PromptTemplate.ProjectPlaceholder,
		},
		LastFailure: lastFailure,
	}, nil
}

// formatChatTitleFailure translates internal runtime states into plain language while preserving verbatim diagnostics.
func formatChatTitleFailure(failure domainchattitle.Failure) string {
	detail := strings.TrimSpace(failure.Detail)
	switch failure.Kind {
	case domainchattitle.FailureNoBackend:
		if detail != "" {
			return chatTitleNoBackendPrefix + chatTitleDiagnosticSeparator + detail
		}
		return chatTitleNoBackendMessage
	case domainchattitle.FailureTimedOut:
		timeout := failure.Timeout
		if timeout <= 0 {
			timeout = chatTitleDefaultTimeoutFallback
		}
		if timeout >= time.Second {
			timeout = timeout.Round(time.Second)
		}
		base := fmt.Sprintf(chatTitleTimedOutTemplate, timeout)
		if detail != "" {
			return base + chatTitleDiagnosticSeparator + detail
		}
		return base
	case domainchattitle.FailureEmptyOutput:
		return chatTitleEmptyOutputMessage
	case domainchattitle.FailureCommand:
		if detail != "" {
			return chatTitleCommandFailedPrefix + chatTitleDiagnosticSeparator + detail
		}
		return chatTitleCommandFailedMessage
	default:
		if detail != "" {
			return chatTitleCommandFailedPrefix + chatTitleDiagnosticSeparator + detail
		}
		return chatTitleCommandFailedMessage
	}
}
