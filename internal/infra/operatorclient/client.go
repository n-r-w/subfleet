// Package operatorclient provides the scoped loopback Operator HTTP and SSE adapter for watch.
package operatorclient

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/loopbackhttp"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

const (
	jsonMedia         = "application/json"  // jsonMedia identifies the generated JSON collection and errors.
	sseMedia          = "text/event-stream" // sseMedia selects the live journal representation.
	acceptHeader      = "Accept"            // acceptHeader selects a representation on the Operator API.
	contentTypeHeader = "Content-Type"      // contentTypeHeader names the representation in a reply.
	listTimeout       = 5 * time.Second     // listTimeout bounds a refresh without expiring an established stream.
)

// Opener creates scoped loopback Operator clients for resolved watch project scopes.
type Opener struct {
	endpoint string // endpoint is the configured daemon loopback URL.
	agent    string // agent is the optional agent scope filter.
}

var _ watchuc.ClientOpener = (*Opener)(nil)

// NewOpener configures an Operator client opener for the requested daemon URL and optional agent filter.
func NewOpener(endpoint, agent string) *Opener {
	return &Opener{
		endpoint: endpoint,
		agent:    agent,
	}
}

// Open validates the loopback origin and binds read-only Operator requests to one watch scope.
func (o *Opener) Open(physicalCWD string, gitCommonDir mo.Option[string]) (watchuc.OperatorClient, error) {
	return newClient(o.endpoint, o.agent, physicalCWD, gitCommonDir)
}

// Client applies one explicit scope to the collection and every selected history request.
type Client struct {
	api          *operator.ClientWithResponses
	project      mo.Option[string] // project is the physical directory filter used outside a Git repository.
	gitCommonDir mo.Option[string] // gitCommonDir is the Git repository scope filter when available.
	agent        mo.Option[string] // agent is the optional initiating agent filter.
}

var _ watchuc.OperatorClient = (*Client)(nil)

// newClient confines read-only requests to the selected loopback origin.
func newClient(endpoint, agent, directory string, gitCommonDir mo.Option[string]) (*Client, error) {
	target, err := loopbackhttp.ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	var project mo.Option[string]
	if gitCommonDir.IsNone() {
		project = mo.Some(directory)
	}
	httpClient := loopbackhttp.NewClient(loopbackhttp.ClientOptions{
		Timeout:               0,
		ResponseHeaderTimeout: listTimeout,
		IdleConnTimeout:       listTimeout,
	})
	api, err := operator.NewClientWithResponses(target.String(), operator.WithHTTPClient(httpClient))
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
func (c *Client) ListSessions(ctx context.Context) ([]watchuc.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	agent, project, gitDir := c.scopePointers()
	res, err := c.api.GetSessionsWithResponse(ctx, &operator.GetSessionsParams{
		Agent:        agent,
		Project:      project,
		GitCommonDir: gitDir,
	}, accept(jsonMedia))
	if err != nil {
		return nil, wrapTransportError(err)
	}
	if res.JSON200 != nil {
		return mapSessions(res.JSON200.Sessions), nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// ListRuns reads scoped progress independently of session discovery and journal replay.
func (c *Client) ListRuns(ctx context.Context) ([]watchuc.WorkflowRun, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	agent, project, gitDir := c.scopePointers()
	res, err := c.api.GetWorkflowRunsWithResponse(ctx, &operator.GetWorkflowRunsParams{
		Agent:        agent,
		Project:      project,
		GitCommonDir: gitDir,
	}, accept(jsonMedia))
	if err != nil {
		return nil, wrapTransportError(err)
	}
	if res.JSON200 != nil {
		return mapWorkflowRuns(res.JSON200.Runs), nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// ListErrors reads the daemon's recent error window with the same filters as the journal.
func (c *Client) ListErrors(ctx context.Context) ([]watchuc.WorkflowError, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	agent, project, gitDir := c.scopePointers()
	res, err := c.api.GetWorkflowErrorsWithResponse(ctx, &operator.GetWorkflowErrorsParams{
		Agent:        agent,
		Project:      project,
		GitCommonDir: gitDir,
	}, accept(jsonMedia))
	if err != nil {
		return nil, wrapTransportError(err)
	}
	if res.JSON200 != nil {
		return mapWorkflowErrors(res.JSON200.Errors), nil
	}
	return nil, readRejection(res.StatusCode(), res.ContentType(), res.Body)
}

// scopePointers converts optional scope filters into nullable query-parameter pointers.
func (c *Client) scopePointers() (agent, project, gitCommonDir *string) {
	return c.agent.ToPointer(), c.project.ToPointer(), c.gitCommonDir.ToPointer()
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
		return nil, wrapTransportError(err)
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
	return &rejectionError{
		status: status,
		detail: detail,
	}
}

// rejectionError carries an HTTP rejection status and operator-readable detail from the Operator API.
type rejectionError struct {
	status int    // status is the HTTP response status code.
	detail string // detail is the extracted error message or status text.
}

// Error formats the HTTP status code and rejection detail.
func (e *rejectionError) Error() string {
	const diagnosticFormat = "HTTP %d: %s"
	return fmt.Sprintf(diagnosticFormat, e.status, e.detail)
}

// Is classifies HTTP 403 and 404 rejections as watchuc.ErrScopeDenied.
func (e *rejectionError) Is(target error) bool {
	return target == watchuc.ErrScopeDenied && (e.status == http.StatusForbidden || e.status == http.StatusNotFound)
}

// transportError places the underlying transport cause ahead of a long request URL while preserving unwrapping.
type transportError struct {
	cause string // cause is the unwrapped underlying transport error message.
	err   error  // err is the original *url.Error preserved for unwrapping.
}

// Error puts the transport cause first so a long request URL cannot hide it.
func (e *transportError) Error() string {
	const separator = " · "
	return e.cause + separator + e.err.Error()
}

// Unwrap preserves the original *url.Error and its causes.
func (e *transportError) Unwrap() error { return e.err }

// wrapTransportError formats *url.Error diagnostics at the HTTP boundary while keeping non-URL errors untouched.
func wrapTransportError(err error) error {
	if err == nil {
		return nil
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok && urlErr.Err != nil {
		return &transportError{
			cause: urlErr.Err.Error(),
			err:   err,
		}
	}
	return err
}

// hasMedia accepts an exact media type with optional parameters.
func hasMedia(value, expected string) bool {
	media, _, err := mime.ParseMediaType(value)
	return err == nil && media == expected
}

// readEvent reads an Operator SSE frame with one JSON data line, ignoring heartbeats and metadata.
func readEvent(reader *bufio.Reader) (execution.HistoryEvent, error) {
	const dataField = "data:"
	var data string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && (line != "" || data != "") {
				err = io.ErrUnexpectedEOF
			}
			return execution.HistoryEvent{}, err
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
			return execution.HistoryEvent{}, fmt.Errorf("decode history frame: %w", decodeErr)
		}
		return mapHistoryEvent(&event), nil
	}
}
