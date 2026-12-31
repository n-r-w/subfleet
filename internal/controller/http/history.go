package http

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// History transfer bounds network stalls without imposing a maximum stream lifetime.
const (
	historyWriteTimeout = 2 * time.Second
	historyCacheHeader  = "Cache-Control"
	historyNoStore      = "no-store"
	varyHeader          = "Vary"
	historyKeepAlive    = 15 * time.Second
	keepAliveFrame      = ": keepalive\n\n"
	sseIDPrefix         = "id: "
	sseDataPrefix       = "\ndata: "
	sseFrameEnd         = "\n\n"
	historyFailed       = "Operator history stream ended"
	mediaNotSupported   = "request application/x-ndjson or text/event-stream"
)

// serveHistory authorizes and prepares history before flushing unbuffered stream headers.
func (s *Service) serveHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(varyHeader, acceptHeader)
	media := selectHistoryMedia(r.Header.Values(acceptHeader))
	if media == "" {
		writeOperatorError(r.Context(), w, http.StatusNotAcceptable, errors.New(mediaNotSupported))
		return
	}
	request, err := parseHistoryRequest(r, media == sseMedia)
	if err != nil {
		writeOperatorError(r.Context(), w, http.StatusBadRequest, err)
		return
	}
	stream, err := s.inspection.OpenHistory(r.Context(), request)
	if err != nil {
		writeOperatorError(r.Context(), w, inspectionStatus(err), err)
		return
	}
	defer stream.Close()

	w.Header().Set(contentTypeHeader, media)
	w.Header().Set(historyCacheHeader, historyNoStore)
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	target := historyWriter{
		writer:     w,
		controller: http.NewResponseController(w),
	}
	if streamErr := target.serve(r.Context(), stream, request.Live); streamErr != nil {
		// Headers are already committed. Do not signal a successful EOF after truncating history.
		_ = target.controller.SetWriteDeadline(time.Now())
		if r.Context().Err() == nil && !errors.Is(streamErr, os.ErrDeadlineExceeded) &&
			!errors.Is(streamErr, net.ErrClosed) {
			slog.WarnContext(r.Context(), historyFailed, "session_id", request.ID, "error", streamErr)
		}
	}
}

// historyWriter owns write deadlines and frame flushing for a single response.
type historyWriter struct {
	writer     http.ResponseWriter
	controller *http.ResponseController
}

// serve sends pages one record at a time and releases writes when the request is canceled.
func (w historyWriter) serve(ctx context.Context, stream HistoryStream, live bool) error {
	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(canceled)
		_ = w.controller.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stop() {
			<-canceled
		}
	}()
	// An initial flush commits chunked HTTP/1.1 framing, including an empty snapshot.
	if err := w.flush(ctx, nil); err != nil {
		return err
	}
	for {
		data, err := historyFrame(ctx, stream, live)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if writeErr := w.flush(ctx, data); writeErr != nil {
			return writeErr
		}
	}
}

// historyFrame obtains a record or an SSE keepalive when the live tail is idle.
func historyFrame(ctx context.Context, stream HistoryStream, live bool) ([]byte, error) {
	if !live {
		event, err := stream.Next(ctx)
		if err != nil {
			return nil, err
		}
		return encodeHistoryEvent(event, false)
	}

	wait, cancel := context.WithTimeout(ctx, historyKeepAlive)
	defer cancel()
	event, err := stream.Next(wait)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return []byte(keepAliveFrame), nil
	}
	if err != nil {
		return nil, err
	}
	return encodeHistoryEvent(event, true)
}

// encodeHistoryEvent places one JSON record on a physical line in either representation.
func encodeHistoryEvent(event execution.HistoryEvent, live bool) ([]byte, error) {
	data, err := json.Marshal(operator.HistoryEvent{
		CreatedAt:    event.CreatedAt,
		Kind:         operator.HistoryEventKind(event.Kind),
		Payload:      historyPayload(&event.Facts),
		PromptNumber: event.PromptNumber,
		Seq:          event.Seq,
		SessionId:    event.SessionID,
	})
	if err != nil {
		return nil, fmt.Errorf("encode history sequence %d: %w", event.Seq, err)
	}
	if !live {
		return append(data, '\n'), nil
	}
	frame := append([]byte(sseIDPrefix), strconv.FormatInt(event.Seq, 10)...)
	frame = append(frame, sseDataPrefix...)
	frame = append(frame, data...)
	return append(frame, sseFrameEnd...), nil
}

// nestedObservations keeps individual wire evidence on the raw history stream.
func nestedObservations(children execution.NestedTools) *[]operator.NestedToolObservation {
	if len(children) == 0 {
		return nil
	}
	result := make([]operator.NestedToolObservation, len(children))
	for i, child := range children {
		result[i] = operator.NestedToolObservation{
			Id:      child.ID,
			Name:    child.Name,
			Done:    child.Done,
			Failed:  child.Failed,
			Command: mo.EmptyableToOption(child.Command).ToPointer(),
			Output:  mo.EmptyableToOption(child.Output).ToPointer(),
			Raw:     mo.EmptyableToOption(child.Raw).ToPointer(),
		}
	}
	return &result
}

// historyPayload projects recorded members into the public payload without replacing absence with a zero value.
func historyPayload(facts *execution.HistoryFacts) operator.HistoryPayload {
	var failure *operator.Failure
	if value, ok := facts.Failure.Get(); ok {
		failure = &operator.Failure{
			Code:           value.Code,
			Message:        value.Message,
			Uncertain:      value.Uncertain,
			MayHaveEffects: value.MayHaveEffects.ToPointer(),
		}
	}
	var wf *operator.WorkflowEvent
	if value, ok := facts.Workflow.Get(); ok {
		encoded := encodeWorkflowEvent(&value)
		wf = &encoded
	}
	var background *bool
	if facts.ToolBackground.OrEmpty() {
		background = new(true)
	}
	return operator.HistoryPayload{
		BackendSessionId: facts.BackendID.ToPointer(),
		Prompt:           facts.Prompt.ToPointer(),
		Kind:             (*operator.HistoryOutputKind)(facts.OutputKind.ToPointer()),
		Text:             facts.Text.ToPointer(),
		Tool:             facts.ToolName.ToPointer(),
		ToolServer:       facts.ToolServer.ToPointer(),
		ToolOutput:       facts.ToolOutput.ToPointer(),
		ToolId:           facts.ToolCallID.ToPointer(),
		ToolBackground:   background,
		NestedTools:      nestedObservations(facts.NestedTools),
		IsError:          facts.Failed.ToPointer(),
		Subject:          facts.ToolSubject.ToPointer(),
		Args:             facts.ToolArgs,
		StoppedBy:        facts.StoppedBy.ToPointer(),
		Outcome:          (*operator.HistoryOutcome)(facts.Outcome.ToPointer()),
		Response:         facts.Response.ToPointer(),
		Failure:          failure,
		Detail:           facts.Detail.ToPointer(),
		PaneScreen:       facts.PaneScreen.ToPointer(),
		HandlerId:        facts.HandlerID.ToPointer(),
		InstalledVersion: facts.InstalledVersion.ToPointer(),
		Workflow:         wf,
	}
}

// flush bounds write and flush together so a stalled peer cannot retain a subscription indefinitely.
func (w historyWriter) flush(ctx context.Context, data []byte) error {
	if err := w.controller.SetWriteDeadline(time.Now().Add(historyWriteTimeout)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) != 0 {
		//nolint:gosec // G705: These frames contain JSON serialization with JSONL or SSE content types, not HTML.
		if _, err := w.writer.Write(data); err != nil {
			return err
		}
	}
	if err := w.controller.Flush(); err != nil {
		return err
	}
	return w.controller.SetWriteDeadline(time.Time{})
}
