package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// HTTP headers, frame delimiters, and log message constants for SSE streaming.
const (
	acceptHeader       = "Accept"
	varyHeader         = "Vary"
	lastEventIDHeader  = "Last-Event-ID"
	sseMedia           = "text/event-stream"
	sseNotAcceptable   = "request text/event-stream"
	sseConnectedFrame  = ": connected\n\n"
	sseKeepAliveFrame  = ": keepalive\n\n"
	sseIDPrefix        = "id: "
	sseEventPrefix     = "event: "
	sseDataPrefix      = "\ndata: "
	sseFrameEnd        = "\n\n"
	webStreamFailedMsg = "Web Monitor SSE stream ended"
)

// Query selectors for cursor-free monitor delivery on the SSE endpoint.
const (
	streamMonitorParam        = "monitor"
	streamMonitorOnlyParam    = "monitor_only"
	streamTaskDigestParam     = "task_digest"
	streamFleetCutParam       = "fleet_cut"
	streamOutcomesCutParam    = "outcomes_cut"
	monitorOnlySelectionError = "monitor_only does not accept task, session, replay, or continuity parameters"
)

// serveStream negotiates and streams unified SSE updates until the client disconnects or errors.
func (s *Service) serveStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(varyHeader, acceptHeader)
	if !acceptsEventStream(r.Header.Values(acceptHeader)) {
		writeWebError(r.Context(), w, http.StatusNotAcceptable, errors.New(sseNotAcceptable))
		return
	}

	req, err := parseStreamRequest(r)
	if err != nil {
		writeWebError(r.Context(), w, http.StatusBadRequest, err)
		return
	}

	w.Header().Set(contentTypeHeader, sseMedia)
	w.Header().Set(cacheControlHeader, cacheNoStore)
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	stream, err := s.monitor.OpenStream(r.Context(), req)
	if err != nil {
		writeWebError(r.Context(), w, http.StatusInternalServerError, err)
		return
	}
	defer stream.Close()

	writer := sseWriter{
		writer:        w,
		controller:    http.NewResponseController(w),
		keepAlive:     s.keepAliveInterval,
		writeTimeout:  s.writeTimeout,
		memoryEnabled: s.memoryEnabled,
	}
	if streamErr := writer.serve(r.Context(), stream); streamErr != nil {
		_ = writer.controller.SetWriteDeadline(time.Now())
		if r.Context().Err() == nil && !errors.Is(streamErr, os.ErrDeadlineExceeded) &&
			!errors.Is(streamErr, net.ErrClosed) {
			slog.WarnContext(r.Context(), webStreamFailedMsg, "error", streamErr)
		}
	}
}

// sseWriter writes deadline-bounded SSE frames and periodic keepalive comments.
type sseWriter struct {
	writer     http.ResponseWriter
	controller *http.ResponseController
	// keepAlive is the idle wait before emitting a keepalive comment.
	keepAlive time.Duration
	// writeTimeout bounds each individual write and flush operation.
	writeTimeout  time.Duration
	memoryEnabled func() bool
}

// serve sends the initial connected comment and loops forwarding stream events until cancellation or error.
func (w sseWriter) serve(ctx context.Context, stream TranscriptStream) error {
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

	// Immediately flush headers + : connected comment so EventSource.onopen fires right away.
	if err := w.flush(ctx, []byte(sseConnectedFrame)); err != nil {
		return err
	}

	for {
		frame, err := w.nextFrame(ctx, stream)
		if err != nil {
			return err
		}
		if writeErr := w.flush(ctx, frame); writeErr != nil {
			return writeErr
		}
	}
}

// nextFrame waits for the next stream event or returns a keepalive frame on idle timeout.
func (w sseWriter) nextFrame(ctx context.Context, stream TranscriptStream) ([]byte, error) {
	waitCtx, cancel := context.WithTimeout(ctx, w.keepAlive)
	defer cancel()

	event, err := stream.ReadNext(waitCtx)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return []byte(sseKeepAliveFrame), nil
	}
	if err != nil {
		return nil, err
	}
	return encodeStreamEvent(&event, event.Kind == StreamEventSessionUpdated && w.memoryEnabled())
}

// flush writes one SSE frame under writeTimeout and clears the deadline afterward.
func (w sseWriter) flush(ctx context.Context, data []byte) error {
	if err := w.controller.SetWriteDeadline(time.Now().Add(w.writeTimeout)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) != 0 {
		//nolint:gosec // G705: SSE text/event-stream frames carry JSON payloads, not HTML.
		if _, err := w.writer.Write(data); err != nil {
			return err
		}
	}
	if err := w.controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if err := w.controller.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}

// encodeStreamEvent encodes a StreamEvent into its SSE wire frame.
func encodeStreamEvent(event *StreamEvent, memoryEnabled bool) ([]byte, error) {
	switch event.Kind {
	case StreamEventTaskActivity:
		item := event.Activity.OrEmpty()
		id := ""
		if !item.Update {
			id = strconv.FormatInt(item.Cursor, 10)
		}
		return formatSSEFrame(id, string(event.Kind), mapTaskActivity(&item))
	case StreamEventTaskChanged, StreamEventTaskReset:
		return formatSSEFrame("", string(event.Kind), struct{}{})
	case StreamEventTasksDeleted:
		return formatSSEFrame("", string(event.Kind), webapi.WebStreamTasksDeleted{TaskIds: event.DeletedTaskIDs})
	case StreamEventFleetChanged:
		return formatSSEFrame("", string(StreamEventFleetChanged), webapi.WebStreamFleetChanged{})
	case StreamEventOutcomesChanged:
		return formatSSEFrame("", string(StreamEventOutcomesChanged), webapi.WebStreamOutcomesChanged{})
	case StreamEventStreamSynced:
		sync := event.Sync.OrEmpty()
		return formatSSEFrame("", string(StreamEventStreamSynced), webapi.WebStreamSynced{
			BootId:     sync.BootID,
			TaskSynced: sync.TaskSynced.ToPointer(),
		})

	case StreamEventWorkspaceChanged:
		return encodeWorkspaceChange(event.WorkspaceRev)
	case StreamEventQuotaChanged:
		return encodeQuotaChange(event.QuotaRev)

	case StreamEventMonitorReady, StreamEventMonitorUpdate, StreamEventMonitorRemoved:
		return encodeMonitorEvent(event.Kind, event.Monitor.OrEmpty())

	case StreamEventSessionMissing:
		return formatSSEFrame("", string(StreamEventSessionMissing), webapi.WebStreamSessionMissing{
			SessionId: event.MissingSessionID,
		})

	case StreamEventSessionUpdated:
		detail, ok := event.Session.Get()
		if !ok {
			return nil, errors.New("session_updated event missing session detail")
		}
		return formatSSEFrame("", string(StreamEventSessionUpdated), mapWebSessionDetail(&detail, memoryEnabled))

	case StreamEventTranscriptPatches:
		return encodeTranscriptBatch(event)

	default:
		return nil, fmt.Errorf("unsupported web stream event kind %q", event.Kind)
	}
}

// encodeTranscriptBatch maps the durable patch batch and its sequence to the SSE wire.
func encodeTranscriptBatch(event *StreamEvent) ([]byte, error) {
	payload, ok := event.TranscriptPatches.Get()
	if !ok {
		return nil, errors.New("transcript_patches event missing payload")
	}
	patches := make([]webapi.TranscriptPatch, 0, len(payload.Patches))
	for i := range payload.Patches {
		patches = append(patches, webapi.TranscriptPatch{
			Op:    webapi.TranscriptPatchOp(payload.Patches[i].Op),
			Entry: mapTranscriptEntry(&payload.Patches[i].Entry),
		})
	}
	var actions *[]webapi.WebAction
	if len(payload.Actions) != 0 {
		mapped := make([]webapi.WebAction, len(payload.Actions))
		for i := range payload.Actions {
			mapped[i] = mapSessionActionValue(&payload.Actions[i])
		}
		actions = &mapped
	}
	return formatSSEFrame(
		strconv.FormatInt(payload.Seq, 10),
		string(StreamEventTranscriptPatches),
		webapi.WebStreamTranscriptPatches{
			Seq:           payload.Seq,
			Patches:       patches,
			Actions:       actions,
			SubagentRoles: &payload.SubagentRoles,
		},
	)
}

// encodeWorkspaceChange writes a cursor-free invalidation with the workspace revision.
func encodeWorkspaceChange(value mo.Option[int64]) ([]byte, error) {
	rev, ok := value.Get()
	if !ok {
		return nil, errors.New("workspace_changed event missing revision")
	}
	return formatSSEFrame("", string(StreamEventWorkspaceChanged), webapi.WebStreamWorkspaceChanged{Rev: rev})
}

// encodeQuotaChange writes a quota invalidation without a resume cursor.
func encodeQuotaChange(value mo.Option[int64]) ([]byte, error) {
	rev, ok := value.Get()
	if !ok {
		return nil, errors.New("quota_changed event missing revision")
	}
	return formatSSEFrame("", string(StreamEventQuotaChanged), webapi.WebStreamQuotaChanged{QuotaRev: rev})
}

// formatSSEFrame serializes body as JSON inside an SSE event frame with optional id.
func formatSSEFrame(id, eventName string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode SSE %s frame: %w", eventName, err)
	}
	var frame []byte
	if id != "" {
		frame = append(frame, sseIDPrefix...)
		frame = append(frame, id...)
		frame = append(frame, '\n')
	}
	frame = append(frame, sseEventPrefix...)
	frame = append(frame, eventName...)
	frame = append(frame, sseDataPrefix...)
	frame = append(frame, data...)
	return append(frame, sseFrameEnd...), nil
}

// parseStreamRequest validates selection, replay, and monitor mode for SSE streaming.
func parseStreamRequest(r *http.Request) (StreamRequest, error) {
	const sessionKey, afterKey = "session", "after_seq"
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return StreamRequest{}, err
	}

	sessionParam, err := singleParam(query[sessionKey], sessionKey)
	if err != nil {
		return StreamRequest{}, err
	}
	if val, ok := sessionParam.Get(); ok && val == "" {
		return StreamRequest{}, errors.New("session must not be empty")
	}

	const taskKey = "task"
	task, err := singleParam(query[taskKey], taskKey)
	if err != nil {
		return StreamRequest{}, err
	}
	if id, ok := task.Get(); ok && (id == "" || sessionParam.IsSome()) {
		return StreamRequest{}, errors.New("expected one nonempty task or session")
	}
	lastID := r.Header.Values(lastEventIDHeader)
	cursor, err := parseStreamCursor(query[afterKey], lastID)
	if err != nil {
		return StreamRequest{}, err
	}
	monitor, monitorOnly, err := parseStreamMode(query, len(lastID) != 0)
	if err != nil {
		return StreamRequest{}, err
	}
	digest, err := parseStreamTaskDigest(query[streamTaskDigestParam], task.IsSome())
	if err != nil {
		return StreamRequest{}, err
	}
	fleet, err := singleParam(query[streamFleetCutParam], streamFleetCutParam)
	if err != nil {
		return StreamRequest{}, err
	}
	outcomes, err := singleParam(query[streamOutcomesCutParam], streamOutcomesCutParam)
	if err != nil {
		return StreamRequest{}, err
	}
	return StreamRequest{
		SessionID:   sessionParam,
		TaskID:      task,
		AfterSeq:    cursor,
		TaskDigest:  digest,
		FleetCut:    fleet,
		OutcomesCut: outcomes,
		Monitor:     monitor || monitorOnly,
		MonitorOnly: monitorOnly,
	}, nil
}

// parseStreamTaskDigest accepts a task-only boot-prefixed SHA-256 proof and normalizes its hex spelling.
func parseStreamTaskDigest(values []string, taskMode bool) (mo.Option[string], error) {
	digest, err := singleParam(values, streamTaskDigestParam)
	if err != nil || digest.IsNone() {
		return digest, err
	}
	bootID, hash, ok := strings.Cut(digest.OrEmpty(), ":")
	if !taskMode || !ok || bootID == "" || len(hash) != hex.EncodedLen(sha256.Size) {
		return mo.None[string](), fmt.Errorf(
			"%s requires a task and a boot-prefixed hexadecimal SHA-256 digest",
			streamTaskDigestParam,
		)
	}
	if _, decodeErr := hex.DecodeString(hash); decodeErr != nil {
		return mo.None[string](), fmt.Errorf("invalid %s: %w", streamTaskDigestParam, decodeErr)
	}
	return mo.Some(bootID + ":" + strings.ToLower(hash)), nil
}

// parseStreamCursor validates the explicit after value before applying a reconnect cursor override.
func parseStreamCursor(after, lastID []string) (int64, error) {
	const afterKey = "after_seq"
	param, err := singleParam(after, afterKey)
	if err != nil {
		return 0, err
	}
	var cursor int64
	if raw, ok := param.Get(); ok {
		cursor, err = parseNonNegativeSeq(raw, afterKey)
		if err != nil {
			return 0, err
		}
	}
	header, err := singleParam(lastID, lastEventIDHeader)
	if err != nil {
		return 0, err
	}
	if raw := header.OrEmpty(); raw != "" {
		return parseNonNegativeSeq(raw, lastEventIDHeader)
	}
	return cursor, nil
}

// parseStreamMode validates standalone mode against the presence of replay and selection controls.
func parseStreamMode(query url.Values, lastID bool) (monitor, monitorOnly bool, err error) {
	monitor, err = streamBool(query, streamMonitorParam)
	if err != nil {
		return false, false, err
	}
	monitorOnly, err = streamBool(query, streamMonitorOnlyParam)
	if err != nil {
		return false, false, err
	}
	if monitorOnly && (query.Has("task") || query.Has("session") || query.Has("after_seq") || lastID ||
		query.Has(streamTaskDigestParam) || query.Has(streamFleetCutParam) || query.Has(streamOutcomesCutParam)) {
		return false, false, errors.New(monitorOnlySelectionError)
	}
	return monitor, monitorOnly, nil
}

// streamBool accepts only the wire boolean spellings, and rejects duplicate values.
func streamBool(query url.Values, key string) (bool, error) {
	value, err := singleParam(query[key], key)
	if err != nil || value.IsNone() {
		return false, err
	}
	switch value.OrEmpty() {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", key)
	}
}

// singleParam returns the sole value of values, none if empty, or an error if repeated.
func singleParam(values []string, name string) (mo.Option[string], error) {
	switch len(values) {
	case 0:
		return mo.None[string](), nil
	case 1:
		return mo.Some(values[0]), nil
	default:
		return mo.None[string](), fmt.Errorf("expected one value for %s", name)
	}
}

// parseNonNegativeSeq parses a base-10 non-negative event sequence number.
func parseNonNegativeSeq(raw, name string) (int64, error) {
	const seqErr = "%s must be a non-negative event sequence"
	seq, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf(seqErr+": %w", name, err)
	}
	if seq < 0 {
		return 0, fmt.Errorf(seqErr, name)
	}
	return seq, nil
}

// acceptPreference tracks the highest-specificity media range matched in an Accept header.
type acceptPreference struct {
	// quality is the effective q-value in [0, 1].
	quality float64
	// specificity ranks exact (3), category (2), and wildcard (1) media ranges.
	specificity int
}

// acceptsEventStream reports whether the HTTP Accept headers permit text/event-stream.
func acceptsEventStream(values []string) bool {
	if len(values) == 0 || strings.TrimSpace(strings.Join(values, "")) == "" {
		return true
	}
	var best acceptPreference
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			media, quality := parseAcceptRange(part)
			best.consider(media, quality)
		}
	}
	return best.quality > 0
}

// parseAcceptRange extracts the media type and q-value from one Accept header entry.
func parseAcceptRange(raw string) (media string, weight float64) {
	const qualityKey = "q"
	media, params, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", 0
	}
	if qRaw, ok := params[qualityKey]; ok {
		q, parseErr := strconv.ParseFloat(qRaw, 64)
		if parseErr != nil || q < 0 || q > 1 {
			return "", 0
		}
		return media, q
	}
	return media, 1
}

// consider updates p when media matches SSE with higher specificity or quality.
func (p *acceptPreference) consider(media string, quality float64) {
	const (
		exactSpec    = 3
		categorySpec = 2
		wildcardSpec = 1
	)
	var spec int
	switch media {
	case sseMedia:
		spec = exactSpec
	case "text/*":
		spec = categorySpec
	case "*/*":
		spec = wildcardSpec
	default:
		return
	}
	if spec > p.specificity || (spec == p.specificity && quality > p.quality) {
		*p = acceptPreference{
			quality:     quality,
			specificity: spec,
		}
	}
}
