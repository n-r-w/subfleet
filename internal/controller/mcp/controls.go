package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/internal/domain/session"
)

const (
	toolSend        = "send" // toolSend submits a follow-up to an owned conversation.
	toolStop        = "stop" // toolStop releases an owned conversation.
	sendDescription = "Send a follow-up message to the subagent in an existing session."
	stopDescription = "Stop work in a subagent session. Use send to continue the same session later."
)

// controlInput selects an owned conversation.
type controlInput struct {
	Token string `json:"orchestrator_token" jsonschema:"Bearer returned by init."`
	ID    string `json:"session_id"         jsonschema:"Session ID returned by start."`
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
	mcp.AddTool(s.server, &mcp.Tool{Name: toolSend, Description: sendDescription}, s.sendTurn)
	//nolint:exhaustruct_v5 // The SDK derives schemas and defaults optional tool metadata.
	mcp.AddTool(s.server, &mcp.Tool{Name: toolStop, Description: stopDescription}, s.stopTurn)
}

// sendTurn acknowledges durable follow-up acceptance.
func (s *Service) sendTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in sendInput,
) (*mcp.CallToolResult, struct{}, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return turnFailure(err), struct{}{}, nil
	}
	defer release()
	if sendErr := s.delegation.Send(ctx, in.Token, in.ID, in.Message); sendErr != nil {
		return turnFailure(sendErr), struct{}{}, nil
	}
	return nil, struct{}{}, nil
}

// stopTurn reports the outcome preserved or settled by release.
func (s *Service) stopTurn(
	ctx context.Context,
	req *mcp.CallToolRequest,
	in controlInput,
) (*mcp.CallToolResult, stopOutput, error) {
	ctx, release, err := s.admitTool(ctx, req)
	if err != nil {
		return turnFailure(err), stopOutput{}, nil
	}
	defer release()
	outcome, err := s.delegation.Stop(ctx, in.Token, in.ID)
	if err != nil {
		return turnFailure(err), stopOutput{}, nil
	}
	return nil, stopOutput{Outcome: outcome}, nil
}
