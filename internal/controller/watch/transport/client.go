// Package transport provides the scoped loopback Operator HTTP and SSE client for watch.
package transport

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/utils/jsonopts"
)

const (
	jsonMedia         = "application/json"  // jsonMedia identifies the generated JSON collection and errors.
	sseMedia          = "text/event-stream" // sseMedia selects the live journal representation.
	acceptHeader      = "Accept"            // acceptHeader selects a representation on the Operator API.
	contentTypeHeader = "Content-Type"      // contentTypeHeader names the representation in a reply.
	listTimeout       = 5 * time.Second     // listTimeout bounds a refresh without expiring an established stream.
)

// Client applies one explicit scope to the collection and every selected history request.
type Client struct {
	api          *operator.ClientWithResponses
	project      mo.Option[string]
	gitCommonDir mo.Option[string]
	agent        mo.Option[string]
}

// New confines read-only requests to the selected loopback origin.
func New(endpoint, agent, directory string, gitCommonDir mo.Option[string]) (*Client, error) {
	target, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse daemon URL: %w", err)
	}
	const httpScheme, httpsScheme, localhost = "http", "https", "localhost"
	host := target.Hostname()
	if (target.Scheme != httpScheme && target.Scheme != httpsScheme) ||
		(!strings.EqualFold(host, localhost) && !net.ParseIP(host).IsLoopback()) ||
		target.User != nil || (target.Path != "" && target.Path != "/") ||
		target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return nil, errors.New("watch daemon URL must be a loopback HTTP(S) origin")
	}
	var project mo.Option[string]
	if gitCommonDir.IsNone() {
		project = mo.Some(directory)
	}
	httpTransport := http.DefaultTransport.(*http.Transport).Clone()
	httpTransport.Proxy = nil
	httpTransport.ResponseHeaderTimeout = listTimeout
	httpTransport.IdleConnTimeout = listTimeout
	api, err := operator.NewClientWithResponses(target.String(), operator.WithHTTPClient(&http.Client{
		Transport:     httpTransport,
		Jar:           nil,
		Timeout:       0,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}))
	if err != nil {
		return nil, err
	}

	return &Client{
		api:          api,
		project:      project,
		gitCommonDir: gitCommonDir,
		agent:        mo.EmptyableToOption(agent),
	}, nil
}

// ListSessions reads the current collection and leaves visibility decisions to the daemon.
func (c *Client) ListSessions(ctx context.Context) ([]operator.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	res, err := c.api.GetSessionsWithResponse(ctx, &operator.GetSessionsParams{
		Agent:        c.agent.ToPointer(),
		Project:      c.project.ToPointer(),
		GitCommonDir: c.gitCommonDir.ToPointer(),
	}, accept(jsonMedia))
	if err != nil {
		return nil, err
	}
	if res.JSON200 != nil {
		return res.JSON200.Sessions, nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// ListRuns reads scoped progress independently of session discovery and journal replay.
func (c *Client) ListRuns(ctx context.Context) ([]operator.WorkflowRun, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	res, err := c.api.GetWorkflowRunsWithResponse(ctx, &operator.GetWorkflowRunsParams{
		Agent:        c.agent.ToPointer(),
		Project:      c.project.ToPointer(),
		GitCommonDir: c.gitCommonDir.ToPointer(),
	}, accept(jsonMedia))
	if err != nil {
		return nil, err
	}
	if res.JSON200 != nil {
		return res.JSON200.Runs, nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// ListErrors reads the daemon's recent error window with the same filters as the journal.
func (c *Client) ListErrors(ctx context.Context) ([]operator.WorkflowError, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	res, err := c.api.GetWorkflowErrorsWithResponse(ctx, &operator.GetWorkflowErrorsParams{
		Agent:        c.agent.ToPointer(),
		Project:      c.project.ToPointer(),
		GitCommonDir: c.gitCommonDir.ToPointer(),
	}, accept(jsonMedia))
	if err != nil {
		return nil, err
	}
	if res.JSON200 != nil {
		return res.JSON200.Errors, nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// journal opens raw SSE without buffering the body through the generated JSON response parser.
func (c *Client) journal(ctx context.Context, id string, after int64) (io.ReadCloser, error) {
	params := operator.GetSessionEventsParams{
		Agent:        c.agent.ToPointer(),
		Project:      c.project.ToPointer(),
		GitCommonDir: c.gitCommonDir.ToPointer(),
		AfterSeq:     nil,
		LastEventID:  nil,
	}
	if after > 0 {
		params.AfterSeq = &after
	}
	res, err := c.api.GetSessionEvents(ctx, id, &params, accept(sseMedia))
	if err != nil {
		return nil, err
	}
	media := res.Header.Get(contentTypeHeader)
	if res.StatusCode == http.StatusOK && hasMedia(media, sseMedia) {
		return res.Body, nil
	}
	if res.StatusCode == http.StatusOK {
		return nil, errors.Join(fmt.Errorf("unexpected history content type %q", media), res.Body.Close())
	}
	body, err := io.ReadAll(res.Body)
	return nil, errors.Join(readRejection(res.StatusCode, media, body), err, res.Body.Close())
}

// accept sets the generated request's representation preference.
func accept(media string) operator.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		req.Header.Set(acceptHeader, media)
		return nil
	}
}

// readRejection retains the original Operator error text and status for display and clearance decisions.
func readRejection(status int, contentType string, body []byte) error {
	detail := strings.TrimSpace(string(body))
	if hasMedia(contentType, jsonMedia) {
		var reply operator.ErrorDetail
		if err := json.Unmarshal(body, &reply); err == nil && reply.Error != "" {
			detail = reply.Error
		}
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	return &RejectionError{
		Status: status,
		Detail: detail,
	}
}

// RejectionError records a non-success response including the daemon's diagnostic.
type RejectionError struct {
	Status int
	Detail string
}

// Error formats the status and original diagnostic for the operator.
func (r *RejectionError) Error() string {
	const diagnosticFormat = "HTTP %d: %s"
	return fmt.Sprintf(diagnosticFormat, r.Status, r.Detail)
}

// IsDenied reports whether err is an Operator rejection that invalidates previously visible data.
func IsDenied(err error) bool {
	r, ok := errors.AsType[*RejectionError](err)
	return ok && (r.Status == http.StatusForbidden || r.Status == http.StatusNotFound)
}

// DiagnosticText puts the transport cause first so a long request URL cannot hide it.
func DiagnosticText(err error) string {
	const separator = " · "
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err.Error() + separator + err.Error()
	}
	return err.Error()
}

// hasMedia accepts an exact media type with optional parameters.
func hasMedia(value, expected string) bool {
	media, _, err := mime.ParseMediaType(value)
	return err == nil && media == expected
}

// readEvent reads an Operator SSE frame with one JSON data line, ignoring heartbeats and metadata.
func readEvent(reader *bufio.Reader) (operator.HistoryEvent, error) {
	const dataField = "data:"
	var data string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && (line != "" || data != "") {
				err = io.ErrUnexpectedEOF
			}
			return operator.HistoryEvent{}, err
		}
		line = strings.TrimRight(line, "\r\n")
		if value, found := strings.CutPrefix(line, dataField); found {
			data = strings.TrimPrefix(value, " ")
		}
		if line != "" || data == "" {
			continue
		}
		var event operator.HistoryEvent
		if decodeErr := json.Unmarshal([]byte(data), &event, jsonopts.PreserveNumbers()); decodeErr != nil {
			return operator.HistoryEvent{}, fmt.Errorf("decode history frame: %w", decodeErr)
		}
		return event, nil
	}
}
