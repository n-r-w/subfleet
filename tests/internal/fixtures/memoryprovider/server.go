//go:build integration

// Package memoryprovider supplies a deterministic loopback server for daemon memory tests.
package memoryprovider

import (
	"cmp"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Routes identify independent provider capabilities.
const (
	Embeddings = "/embeddings"
	Rerank     = "/rerank"
)

// Payload is the union of the two provider request bodies.
type Payload struct {
	// Model selects the provider configuration in use.
	Model string `json:"model"`
	// Input contains the embedding texts in request order.
	Input []string `json:"input"`
	// Query and Documents are the independent reranker inputs.
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	// TopN limits the number of reranker results.
	TopN int `json:"top_n"`
}

// Request records the public provider wire request without persisting the bearer value.
type Request struct {
	// Path identifies the endpoint that received the request.
	Path string
	// Header contains all headers except Authorization.
	Header http.Header
	// Authorized reports whether the expected authorization header matched.
	Authorized bool
	// Body retains the exact request bytes for payload-hygiene checks.
	Body string
	// Payload exposes the parsed request fields for semantic assertions.
	Payload Payload
}

// Reply overrides a normal provider response with an exact status and body.
type Reply struct {
	// Status is the HTTP status code to send.
	Status int
	// Body can be a valid or intentionally malformed provider response.
	Body string
}

// Gate controls one matching inbound request until it is released or canceled.
type Gate struct {
	// Entered closes when the matching request is recorded.
	Entered <-chan struct{}
	// Canceled closes when the client abandons the gated request.
	Canceled <-chan struct{}
	// Release allows the normal reply to proceed and is safe to call more than once.
	Release func()
}

// pendingGate holds the channels and immutable selector for a one-shot request barrier.
type pendingGate struct {
	// match selects the one request that must wait.
	match func(Request) bool
	// entered, canceled, and release are the test-facing lifecycle signals.
	entered  chan struct{}
	canceled chan struct{}
	release  chan struct{}
}

// Server records every call and serves deterministic responses or injected faults.
type Server struct {
	// URL is the base URL passed to the daemon.
	URL string
	// mu guards request history, overrides, and one-shot gate selection.
	mu sync.Mutex
	// calls contains immutable request snapshots in order of receipt.
	calls []Request
	// faults overrides responses independently by endpoint.
	faults map[string]func(Request) Reply
	// gates holds selectors in registration order until matched.
	gates []pendingGate
	// vector maps model and text to a deterministic embedding without mutating shared state.
	vector func(string, string) []float32
	// key is an optional expected bearer value, used only for comparison.
	key string
	// done unblocks handlers before the server closes.
	done <-chan struct{}
}

// Start serves isolated loopback requests, using ConceptVector if vector is nil.
func Start(t *testing.T, key string, vector func(string, string) []float32) *Server {
	t.Helper()
	if vector == nil {
		vector = ConceptVector
	}
	fixture := &Server{
		URL:    "",
		mu:     sync.Mutex{},
		calls:  nil,
		faults: make(map[string]func(Request) Reply),
		gates:  nil,
		vector: vector,
		key:    key,
		done:   t.Context().Done(),
	}
	httpServer := httptest.NewServer(http.HandlerFunc(fixture.serve))
	fixture.URL = httpServer.URL
	t.Cleanup(httpServer.Close)
	return fixture
}

// Requests returns detached snapshots of all recorded calls, or of one endpoint.
func (s *Server) Requests(path string) []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Request
	for _, call := range s.calls {
		if path != "" && call.Path != path {
			continue
		}
		call.Header = call.Header.Clone()
		call.Payload.Input = slices.Clone(call.Payload.Input)
		call.Payload.Documents = slices.Clone(call.Payload.Documents)
		out = append(out, call)
	}
	return out
}

// Respond injects a response by endpoint. A nil callback restores normal responses.
func (s *Server) Respond(path string, fault func(Request) Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[path] = fault
}

// PauseNext stops the first request satisfying match without blocking other calls.
func (s *Server) PauseNext(match func(Request) bool) Gate {
	gate := pendingGate{
		match:    match,
		entered:  make(chan struct{}),
		canceled: make(chan struct{}),
		release:  make(chan struct{}),
	}
	s.mu.Lock()
	s.gates = append(s.gates, gate)
	s.mu.Unlock()
	return Gate{
		Entered:  gate.entered,
		Canceled: gate.canceled,
		Release:  sync.OnceFunc(func() { close(gate.release) }),
	}
}

// serve records requests before any injected delay or failure.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	raw, readErr := io.ReadAll(r.Body)
	var payload Payload
	decodeErr := json.Unmarshal(raw, &payload)
	header := r.Header.Clone()
	wantAuth := ""
	if s.key != "" {
		wantAuth = "Bearer " + s.key
	}
	authorized := header.Get("Authorization") == wantAuth
	header.Del("Authorization")
	request := Request{
		Path:       r.URL.Path,
		Header:     header,
		Authorized: authorized,
		Body:       string(raw),
		Payload:    payload,
	}
	gate, fault := s.admit(request)
	if gate.entered != nil {
		select {
		case <-gate.release:
		case <-r.Context().Done():
			close(gate.canceled)
			return
		case <-s.done:
			return
		}
	}
	if !authorized {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost || readErr != nil || decodeErr != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if fault != nil {
		reply := fault(request)
		w.WriteHeader(reply.Status)
		_, _ = io.WriteString(w, reply.Body)
		return
	}
	if !s.writeResponse(w, request) {
		w.WriteHeader(http.StatusNotFound)
	}
}

// admit takes a snapshot of the response policy and gives each matching gate one request.
func (s *Server) admit(req Request) (pendingGate, func(Request) Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, req)
	for i, gate := range s.gates {
		if gate.match(req) {
			s.gates = slices.Delete(s.gates, i, i+1)
			close(gate.entered)
			return gate, s.faults[req.Path]
		}
	}
	return pendingGate{}, s.faults[req.Path]
}

// writeResponse returns one vector per input or one score per reranked document.
func (s *Server) writeResponse(w io.Writer, request Request) bool {
	p := request.Payload
	switch request.Path {
	case Embeddings:
		data := make([]map[string]any, len(p.Input))
		for i, input := range p.Input {
			data[i] = map[string]any{"index": i, "embedding": s.vector(p.Model, input)}
		}
		_ = json.MarshalWrite(w, map[string]any{"data": data})
	case Rerank:
		type result struct {
			Index int     `json:"index"`
			Score float32 `json:"relevance_score"`
		}
		query := ConceptVector(p.Model, p.Query)
		results := make([]result, 0, len(p.Documents))
		for i, doc := range p.Documents {
			vector := ConceptVector(p.Model, doc)
			var score float32
			for coordinate, weight := range query {
				score += weight * vector[coordinate]
			}
			results = append(results, result{
				Index: i,
				Score: score,
			})
		}
		slices.SortStableFunc(results, func(a, b result) int {
			return cmp.Compare(b.Score, a.Score)
		})
		_ = json.MarshalWrite(w, map[string]any{"results": results[:min(p.TopN, len(results))]})
	default:
		return false
	}
	return true
}

// ConceptVector maps Russian and English paraphrases into a shared unit basis.
func ConceptVector(model, text string) []float32 {
	text = strings.ToLower(text)
	concepts := [][2]string{{"compaction", "сжатие"}, {"blueprint", "чертёж"}, {"restart", "перезапуск"}}
	dimension := len(concepts) + 1
	index := len(concepts)
	for i, variants := range concepts {
		if strings.Contains(text, variants[0]) || strings.Contains(text, variants[1]) {
			index = i
			break
		}
	}
	// Keep concepts orthogonal within each pin, with a different basis for different models.
	var offset int
	for _, ch := range model {
		offset = (offset + int(ch)) % dimension
	}
	out := make([]float32, dimension)
	out[(index+offset)%dimension] = 1
	return out
}
