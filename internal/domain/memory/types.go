package memory

import "errors"

// RetrievalMode reports how history was retrieved.
type RetrievalMode string

// Retrieval modes distinguish ranked, literal, and unavailable retrieval.
const (
	ModeDisabled         RetrievalMode = "disabled"
	ModeFullText         RetrievalMode = "full_text"
	ModeHybrid           RetrievalMode = "hybrid"
	ModeFullTextFallback RetrievalMode = "full_text_fallback"
	ModeExact            RetrievalMode = "exact"
)

// ProviderHealthStatus reports the availability of an optional inference provider.
type ProviderHealthStatus string

// Provider health states distinguish absent configuration from runtime failure.
const (
	ProviderDisabled    ProviderHealthStatus = "disabled"
	ProviderHealthy     ProviderHealthStatus = "healthy"
	ProviderUnavailable ProviderHealthStatus = "unavailable"
)

// Errors classify memory operation failures independently of the transport.
var (
	ErrMemoryDisabled    = errors.New("memory is disabled")
	ErrScopeDenied       = errors.New("memory scope denied")
	ErrTargetNotFound    = errors.New("memory target not found")
	ErrAmbiguousChildRef = errors.New("ambiguous child reference")
	ErrRebuildInProgress = errors.New("memory index rebuild in progress")
	ErrInvalidQuery      = errors.New("invalid memory query")
	ErrAnchorNotFound    = errors.New("history anchor not found")
)
