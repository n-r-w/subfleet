package chat

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/samber/mo"
)

// CatalogSnapshot holds a cached per-orchestrator model inventory and its image provenance.
type CatalogSnapshot struct {
	// Models lists the discovered selectable models and their supported thinking levels.
	Models []Model
	// Images maps model names to discovered image support and optional published count ceilings.
	Images map[string]ImageLimits
	// ImageKnown reports whether this snapshot includes authoritative image support data.
	ImageKnown bool
}

// Supports reports whether the snapshot advertises the requested model and thinking pair.
func (c CatalogSnapshot) Supports(v Selection) bool {
	return modelsSupport(c.Models, v)
}

// Clone returns an independent copy of the catalog snapshot.
func (c CatalogSnapshot) Clone() CatalogSnapshot {
	var models []Model
	if len(c.Models) > 0 {
		models = make([]Model, len(c.Models))
		for i, m := range c.Models {
			models[i] = Model{
				Name:      m.Name,
				Thinking:  slices.Clone(m.Thinking),
				ModelOnly: m.ModelOnly,
			}
		}
	}
	return CatalogSnapshot{
		Models:     models,
		Images:     maps.Clone(c.Images),
		ImageKnown: c.ImageKnown,
	}
}

// HoldKind classifies why a definitely-unsent prompt was returned to the paused queue before dispatch.
type HoldKind string

// Hold kinds distinguish unavailable model selections from incompatible image attachments.
const (
	HoldSelection  HoldKind = "selection"
	HoldImageLimit HoldKind = "image_limit"
)

// HoldNotice explains why a pre-write check returned a prompt to the paused queue.
type HoldNotice struct {
	// Kind classifies the pre-write condition that held the prompt.
	Kind HoldKind
	// Reason describes the unavailability or attachment limit for the operator.
	Reason string
	// Selection records the rejected model and thinking choice when Kind is HoldSelection.
	Selection mo.Option[Selection]
	// ItemID identifies the held queued message.
	ItemID int64
}

// OrchestratorState holds durable per-orchestrator catalog cache and remembered selection state.
type OrchestratorState struct {
	// Configuration is the named managed orchestrator key from configuration.
	Configuration string
	// BackendBinding uniquely identifies the compatible backend alias, driver, profile, and binary.
	BackendBinding string
	// Catalog holds the latest observed model inventory and image metadata.
	Catalog CatalogSnapshot
	// CatalogUpdatedAtMS records when Catalog was last observed, in Unix milliseconds.
	CatalogUpdatedAtMS mo.Option[int64]
	// DefaultSelection is the remembered operator model and thinking choice under the active static baseline.
	DefaultSelection mo.Option[Selection]
	// StaticSelection is the reconciled static configuration baseline for this orchestrator.
	StaticSelection Selection
}

// BackendBindingKey encodes the backend compatibility tuple as an unambiguous canonical string.
func BackendBindingKey(backendName, driver, profile, bin string) string {
	return fmt.Sprintf(
		"[%s,%s,%s,%s]",
		strconv.Quote(backendName),
		strconv.Quote(driver),
		strconv.Quote(profile),
		strconv.Quote(bin),
	)
}

// SelectionFromStatic constructs an optional Selection when static configuration specifies model or thinking.
func SelectionFromStatic(model, thinking string) mo.Option[Selection] {
	if model == "" && thinking == "" {
		return mo.None[Selection]()
	}
	return mo.Some(Selection{
		Model:    model,
		Thinking: thinking,
	})
}

// ResolveDefaultSelection applies remembered-default, static-config, and native-default precedence.
func ResolveDefaultSelection(
	state OrchestratorState,
	backendBinding string,
	static Selection,
) mo.Option[Selection] {
	if state.BackendBinding == backendBinding && state.StaticSelection == static {
		if remembered, ok := state.DefaultSelection.Get(); ok && remembered.Model != "" {
			if len(state.Catalog.Models) == 0 || state.Catalog.Supports(remembered) {
				return mo.Some(remembered)
			}
		}
	}
	return SelectionFromStatic(static.Model, static.Thinking)
}
