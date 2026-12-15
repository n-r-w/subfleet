package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet/internal/domain/session"
)

const (
	toolSend        = "subagent_send" // toolSend submits a follow-up to an owned conversation.
	toolStop        = "subagent_stop" // toolStop releases an owned conversation.
	sendDescription = "Send a follow-up message to the subagent in an existing session. " +
		"If the result is lost, repeat only if you can confirm the message was not processed."
	stopDescription = "Stop work in a subagent session. If the result is lost, check subagent_status. " +
		"Use subagent_send to continue a resumable session."
)

// controlInput selects an owned conversation.
type controlInput struct {
	discoveryInput
	ID string `json:"session_id" jsonschema:"Session ID returned by subagent_start."`
}

// sendInput supplies a follow-up to the selected conversation.
type sendInput struct {
	controlInput
	Message string `json:"message" jsonschema:"Follow-up prompt."`
}

// stopOutput returns the outcome after releasing work.
type stopOutput struct {
	Outcome session.Outcome `json:"outcome"`
}

// registerControls exposes commands for existing conversations.
func (s *Service) registerControls() {
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	addTool(s, &mcp.Tool{Name: toolSend, Description: sendDescription}, s.sendTurn)
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	addTool(s, &mcp.Tool{Name: toolStop, Description: stopDescription}, s.stopTurn)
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
	actor, err := s.orchestrators.VerifyOrchestrator(ctx, in.credentials(ctx))
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, s.sessions.Send(ctx, actor.OrchestratorID.OrEmpty(), in.ID, in.Message)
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
	actor, err := s.orchestrators.VerifyOrchestrator(ctx, in.credentials(ctx))
	if err != nil {
		return stopOutput{}, err
	}
	outcome, err := s.sessions.Stop(ctx, actor.OrchestratorID.OrEmpty(), in.ID)
	return stopOutput{Outcome: outcome}, err
}
