package http

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/samber/mo"
)

// History header names and representations used on the wire.
const (
	contentTypeHeader = "Content-Type"
	acceptHeader      = "Accept"
	lastEventIDHeader = "Last-Event-ID"
	jsonMedia         = "application/json"
	jsonlMedia        = "application/x-ndjson"
	sseMedia          = "text/event-stream"
)

// parseHistoryRequest validates the dedicated route's parameters without invoking the strict JSON server.
func parseHistoryRequest(r *http.Request, live bool) (HistoryRequest, error) {
	const projectKey, afterKey, idKey = "project", "after_seq", "id"
	const gitCommonDirKey = "git_common_dir"
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return HistoryRequest{}, err
	}
	initiator, err := singleParameter(query[agentKey], agentKey)
	if err != nil {
		return HistoryRequest{}, err
	}
	project, err := singleParameter(query[projectKey], projectKey)
	if err != nil {
		return HistoryRequest{}, err
	}
	gitCommonDir, err := singleParameter(query[gitCommonDirKey], gitCommonDirKey)
	if err != nil {
		return HistoryRequest{}, err
	}
	after, err := singleParameter(query[afterKey], afterKey)
	if err != nil {
		return HistoryRequest{}, err
	}
	cursor := int64(0)
	if value, ok := after.Get(); ok {
		cursor, err = parseSequence(value, afterKey)
		if err != nil {
			return HistoryRequest{}, err
		}
	}
	if live {
		header, headerErr := singleParameter(r.Header.Values(lastEventIDHeader), lastEventIDHeader)
		if headerErr != nil {
			return HistoryRequest{}, headerErr
		}
		// An empty EventSource cursor means no last event was received.
		if value := header.OrEmpty(); value != "" {
			cursor, err = parseSequence(value, lastEventIDHeader)
			if err != nil {
				return HistoryRequest{}, err
			}
		}
	}
	return HistoryRequest{
		Selection: SessionSelection{
			Initiator:    initiator,
			Project:      project,
			GitCommonDir: gitCommonDir,
		},
		ID:    r.PathValue(idKey),
		After: cursor,
		Live:  live,
	}, nil
}

// singleParameter distinguishes omission from a present empty parameter and rejects ambiguity.
func singleParameter(values []string, name string) (mo.Option[string], error) {
	switch len(values) {
	case 0:
		return mo.None[string](), nil
	case 1:
		return mo.Some(values[0]), nil
	default:
		return mo.None[string](), fmt.Errorf("expected one value for %s", name)
	}
}

// parseSequence validates the exclusive committed-event cursor.
func parseSequence(value, name string) (int64, error) {
	const sequenceError = "%s must be a non-negative event sequence"
	cursor, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf(sequenceError+": %w", name, err)
	}
	if cursor < 0 {
		return 0, fmt.Errorf(sequenceError, name)
	}
	return cursor, nil
}

// preference is the best applicable Accept range for one representation.
type preference struct {
	// quality is the negotiated q-value weight in [0, 1].
	quality float64
	// specificity ranks exact match (3) over type wildcard (2) and */* (1).
	specificity int
}

// selectHistoryMedia defaults to JSONL for missing or wildcard-only Accept.
func selectHistoryMedia(values []string) string {
	if len(values) == 0 || strings.TrimSpace(strings.Join(values, "")) == "" {
		return jsonlMedia
	}
	var jsonl, sse preference
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			media, quality := parseMediaRange(part)
			jsonl.consider(media, jsonlMedia, quality)
			sse.consider(media, sseMedia, quality)
		}
	}
	switch {
	case sse.quality > jsonl.quality || sse.quality > 0 && sse.quality == jsonl.quality &&
		sse.specificity > jsonl.specificity:
		return sseMedia
	case jsonl.quality > 0:
		return jsonlMedia
	default:
		return ""
	}
}

// parseMediaRange uses the standard media parser and rejects invalid quality values.
func parseMediaRange(value string) (media string, weight float64) {
	const qualityKey = "q"
	media, parameters, err := mime.ParseMediaType(value)
	if err != nil {
		return "", 0
	}
	if raw, ok := parameters[qualityKey]; ok {
		quality, parseErr := strconv.ParseFloat(raw, 64)
		if parseErr != nil || !(quality >= 0 && quality <= 1) {
			return "", 0
		}
		return media, quality
	}
	return media, 1
}

// consider lets a specific range override a wildcard, including an explicit quality of zero.
func (p *preference) consider(media, offered string, quality float64) {
	const wildcard = "*/*"
	category, _, _ := strings.Cut(offered, "/")
	var specificity int
	switch media {
	case offered:
		specificity = 3
	case category + "/*":
		specificity = 2
	case wildcard:
		specificity = 1
	default:
		return
	}
	if specificity > p.specificity || specificity == p.specificity && quality > p.quality {
		*p = preference{
			quality:     quality,
			specificity: specificity,
		}
	}
}
