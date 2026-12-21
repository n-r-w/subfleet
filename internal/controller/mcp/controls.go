package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// toolSend submits a follow-up to an owned conversation.
	toolSend = "subagent_send"
	// toolStop releases an owned conversation.
	toolStop = "subagent_stop"
	// sendDescription summarizes subagent_send usage and lost-response recovery.
	sendDescription = "Send a follow-up message to an idle, suspended, or running session in the background; " +
		"Read any unread result with subagent_wait before sending a follow-up. Running sessions can be steered. " +
		"If this call's response is lost, repeat only if you can confirm the message was not processed."
	// stopDescription summarizes subagent_stop behavior and session reuse after stopping.
	stopDescription = "Stop work in a subagent session and return its outcome without response text. " +
		"A successful stop consumes stopped or failed outcomes; use subagent_wait for an unread completed result. " +
		"If this call's response is lost, check subagent_status. " +
		"Stopped sessions remain available for follow-ups with subagent_send " +
		"unless an error prevented clean release."
)

// controlInput selects an owned conversation.
type controlInput struct {
	discoveryInput
	// ID is the local session identifier under the caller's orchestrator token.
	ID string `json:"session_id" jsonschema:"ID of a subagent session under this orchestrator_token."`
}

// sendInput supplies a follow-up to the selected conversation.
type sendInput struct {
	controlInput
	// Message is the follow-up prompt delivered to the target session.
	Message string `json:"message" jsonschema:"Follow-up prompt."`
}

// stopOutput returns the outcome after releasing work.
type stopOutput struct {
	// Outcome is the session outcome preserved or settled by stopping.
	Outcome execution.Outcome `json:"outcome"`
}

// registerControls exposes commands for existing conversations.
func (s *Service) registerControls() {
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolSend,
			Description: sendDescription,
			Annotations: writeAnnotations(true, false, true),
		},
		s.sendTurn,
	)
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	addTool(
		s,
		&mcp.Tool{
			Name:        toolStop,
			Description: stopDescription,
			Annotations: writeAnnotations(true, true, false),
		},
		s.stopTurn,
	)
}

// sendTurn acknowledges durable follow-up acceptance.
func (s *Service) sendTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in sendInput,
) (struct{}, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return struct{}{}, err
	}
	defer release()
	return struct{}{}, s.usecase.SendSubagent(ctx, in.credentials(ctx), in.ID, in.Message)
}

// stopTurn reports the outcome preserved or settled by release.
func (s *Service) stopTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in controlInput,
) (stopOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return stopOutput{}, err
	}
	defer release()
	outcome, err := s.usecase.StopSubagent(ctx, in.credentials(ctx), in.ID)
	return stopOutput{Outcome: outcome}, err
}
