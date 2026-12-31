package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// storedCatalogDTO encodes chat.CatalogSnapshot for managed_orchestrator_state.catalog_json.
type storedCatalogDTO struct {
	// Models lists cached selectable models and their supported thinking tiers.
	Models []storedModelDTO `json:"models,omitempty"`
	// Images maps model names to cached image support and optional published count ceilings.
	Images map[string]storedImageLimitsDTO `json:"images,omitempty"`
	// ImageKnown reports whether this cached snapshot includes authoritative image support metadata.
	ImageKnown bool `json:"image_known,omitempty"`
}

// storedModelDTO encodes one chat.Model entry in managed_orchestrator_state.catalog_json.
type storedModelDTO struct {
	// Name is the native model identifier.
	Name string `json:"name"`
	// Thinking lists supported thinking tiers for Name.
	Thinking []string `json:"thinking,omitempty"`
	// ModelOnly reports whether selecting Name without a thinking tier is valid.
	ModelOnly bool `json:"model_only,omitempty"`
}

// storedImageLimitsDTO encodes one chat.ImageLimits entry in managed_orchestrator_state.catalog_json.
type storedImageLimitsDTO struct {
	// Supported reports whether the model accepts image attachments.
	Supported bool `json:"supported"`
	// MaxPerMessage limits images in one message when published.
	MaxPerMessage *int32 `json:"max_per_message,omitempty"`
	// MaxPerRequest limits images in one request when published.
	MaxPerRequest *int32 `json:"max_per_request,omitempty"`
}

// marshalCatalogSnapshot serializes a domain catalog snapshot into the repository-local JSON DTO.
func marshalCatalogSnapshot(snapshot chat.CatalogSnapshot) (string, error) {
	dto := storedCatalogDTO{
		Models:     nil,
		Images:     nil,
		ImageKnown: snapshot.ImageKnown,
	}
	if len(snapshot.Models) > 0 {
		dto.Models = make([]storedModelDTO, len(snapshot.Models))
		for i, m := range snapshot.Models {
			dto.Models[i] = storedModelDTO{
				Name:      m.Name,
				Thinking:  slices.Clone(m.Thinking),
				ModelOnly: m.ModelOnly,
			}
		}
	}
	if len(snapshot.Images) > 0 {
		dto.Images = make(map[string]storedImageLimitsDTO, len(snapshot.Images))
		for name, limits := range snapshot.Images {
			dto.Images[name] = storedImageLimitsDTO{
				Supported:     limits.Supported,
				MaxPerMessage: limits.MaxPerMessage.ToPointer(),
				MaxPerRequest: limits.MaxPerRequest.ToPointer(),
			}
		}
	}
	raw, err := json.Marshal(dto)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// unmarshalCatalogSnapshot decodes managed_orchestrator_state.catalog_json into a domain catalog snapshot.
func unmarshalCatalogSnapshot(raw []byte) (chat.CatalogSnapshot, error) {
	if len(raw) == 0 {
		return chat.CatalogSnapshot{}, nil
	}
	var dto storedCatalogDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		return chat.CatalogSnapshot{}, err
	}
	out := chat.CatalogSnapshot{
		Models:     nil,
		Images:     nil,
		ImageKnown: dto.ImageKnown,
	}
	if len(dto.Models) > 0 {
		out.Models = make([]chat.Model, len(dto.Models))
		for i, m := range dto.Models {
			out.Models[i] = chat.Model{
				Name:      m.Name,
				Thinking:  slices.Clone(m.Thinking),
				ModelOnly: m.ModelOnly,
			}
		}
	}
	if len(dto.Images) > 0 {
		out.Images = make(map[string]chat.ImageLimits, len(dto.Images))
		for name, limits := range dto.Images {
			out.Images[name] = chat.ImageLimits{
				Supported:     limits.Supported,
				MaxPerMessage: mo.PointerToOption(limits.MaxPerMessage),
				MaxPerRequest: mo.PointerToOption(limits.MaxPerRequest),
			}
		}
	}
	return out, nil
}

// reconciledRow holds the minimal existing columns needed to reconcile one orchestrator state row.
type reconciledRow struct {
	// backendBinding is the persisted backend compatibility key.
	backendBinding string
	// staticModel is the previously reconciled static model default.
	staticModel string
	// staticThinking is the previously reconciled static thinking default.
	staticThinking string
}

// ReconcileOrchestrators reconciles durable per-orchestrator catalog and default state in one writer transaction.
func (s *Service) ReconcileOrchestrators(ctx context.Context, targets []uc.OrchestratorTarget) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		existing, err := loadReconciledRowsTx(ctx, tx)
		if err != nil {
			return err
		}
		configured := make(map[string]struct{}, len(targets))
		for _, target := range targets {
			configured[target.Configuration] = struct{}{}
		}
		const deleteRemoved = `DELETE FROM managed_orchestrator_state WHERE configuration=?`
		for name := range existing {
			if _, ok := configured[name]; !ok {
				if _, execErr := tx.ExecContext(ctx, deleteRemoved, name); execErr != nil {
					return execErr
				}
			}
		}
		const replaceRow = `INSERT INTO managed_orchestrator_state(
 configuration,backend_binding,catalog_json,catalog_updated_at_ms,
 default_model,default_thinking,static_model,static_thinking
) VALUES(?,?,'{}',NULL,'','',?,?)
ON CONFLICT(configuration) DO UPDATE SET
 backend_binding=excluded.backend_binding,
 catalog_json='{}',
 catalog_updated_at_ms=NULL,
 default_model='',
 default_thinking='',
 static_model=excluded.static_model,
 static_thinking=excluded.static_thinking`
		const resetStatic = `UPDATE managed_orchestrator_state
 SET default_model='',default_thinking='',static_model=?,static_thinking=?
 WHERE configuration=?`
		for _, target := range targets {
			prior, found := existing[target.Configuration]
			switch {
			case !found || prior.backendBinding != target.BackendBinding:
				if _, execErr := tx.ExecContext(
					ctx,
					replaceRow,
					target.Configuration,
					target.BackendBinding,
					target.StaticSelection.Model,
					target.StaticSelection.Thinking,
				); execErr != nil {
					return execErr
				}
			case prior.staticModel != target.StaticSelection.Model ||
				prior.staticThinking != target.StaticSelection.Thinking:
				if _, execErr := tx.ExecContext(
					ctx,
					resetStatic,
					target.StaticSelection.Model,
					target.StaticSelection.Thinking,
					target.Configuration,
				); execErr != nil {
					return execErr
				}
			}
		}
		return nil
	})
}

// loadReconciledRowsTx loads all existing orchestrator reconciliation keys inside the caller's writer transaction.
func loadReconciledRowsTx(ctx context.Context, tx *sql.Tx) (_ map[string]reconciledRow, err error) {
	const query = `SELECT configuration,backend_binding,static_model,static_thinking FROM managed_orchestrator_state`
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out := make(map[string]reconciledRow)
	for rows.Next() {
		var name string
		var row reconciledRow
		if scanErr := rows.Scan(&name, &row.backendBinding, &row.staticModel, &row.staticThinking); scanErr != nil {
			return nil, scanErr
		}
		out[name] = row
	}
	return out, rows.Err()
}

// orchestratorStateSelect projects the columns decoded by scanOrchestratorState.
const orchestratorStateSelect = `SELECT configuration,backend_binding,catalog_json,catalog_updated_at_ms,
 default_model,default_thinking,static_model,static_thinking
 FROM managed_orchestrator_state`

// ReadOrchestratorStates loads all reconciled per-orchestrator catalog and default rows ordered by configuration.
func (s *Service) ReadOrchestratorStates(ctx context.Context) (_ []chat.OrchestratorState, err error) {
	const query = orchestratorStateSelect + ` ORDER BY configuration`
	rows, err := s.db.Reader.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var out []chat.OrchestratorState
	for rows.Next() {
		state, scanErr := scanOrchestratorState(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, state)
	}
	return out, rows.Err()
}

// ReadOrchestratorState loads one reconciled per-orchestrator state row by configuration name.
func (s *Service) ReadOrchestratorState(
	ctx context.Context,
	configuration string,
) (chat.OrchestratorState, bool, error) {
	return readOrchestratorStateRow(ctx, s.db.Reader, configuration)
}

// readOrchestratorStateTx loads one reconciled per-orchestrator state row inside the caller's transaction.
func readOrchestratorStateTx(
	ctx context.Context,
	tx *sql.Tx,
	configuration string,
) (chat.OrchestratorState, bool, error) {
	return readOrchestratorStateRow(ctx, tx, configuration)
}

// rowQuerier abstracts *sql.DB and *sql.Tx single-row queries for shared orchestrator state reads.
type rowQuerier interface {
	// QueryRowContext executes a query expected to return at most one row.
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readOrchestratorStateRow loads one managed_orchestrator_state row by configuration name from q.
func readOrchestratorStateRow(
	ctx context.Context,
	q rowQuerier,
	configuration string,
) (chat.OrchestratorState, bool, error) {
	const query = orchestratorStateSelect + ` WHERE configuration=?`
	state, err := scanOrchestratorState(q.QueryRowContext(ctx, query, configuration))
	if errors.Is(err, sql.ErrNoRows) {
		return chat.OrchestratorState{}, false, nil
	}
	if err != nil {
		return chat.OrchestratorState{}, false, err
	}
	return state, true, nil
}

// rowScanner abstracts *sql.Row and *sql.Rows for shared orchestrator row decoding.
type rowScanner interface {
	Scan(dest ...any) error
}

// scanOrchestratorState decodes one managed_orchestrator_state row into a domain OrchestratorState.
func scanOrchestratorState(scanner rowScanner) (chat.OrchestratorState, error) {
	var (
		state          chat.OrchestratorState
		catalogRaw     []byte
		updatedAtMS    sql.NullInt64
		defaultModel   string
		defaultThink   string
		staticModel    string
		staticThinking string
	)
	if err := scanner.Scan(
		&state.Configuration,
		&state.BackendBinding,
		&catalogRaw,
		&updatedAtMS,
		&defaultModel,
		&defaultThink,
		&staticModel,
		&staticThinking,
	); err != nil {
		return chat.OrchestratorState{}, err
	}
	catalog, err := unmarshalCatalogSnapshot(catalogRaw)
	if err != nil {
		return chat.OrchestratorState{}, err
	}
	state.Catalog = catalog
	state.CatalogUpdatedAtMS = mo.TupleToOption(updatedAtMS.Int64, updatedAtMS.Valid)
	state.DefaultSelection = chat.SelectionFromStatic(defaultModel, defaultThink)
	state.StaticSelection = chat.Selection{
		Model:    staticModel,
		Thinking: staticThinking,
	}
	return state, nil
}

// SaveOrchestratorCatalog persists an observed non-empty catalog snapshot guarded by backend binding and timestamp.
func (s *Service) SaveOrchestratorCatalog(ctx context.Context, update uc.OrchestratorCatalogUpdate) error {
	if update.Configuration == "" || len(update.Catalog.Models) == 0 {
		return nil
	}
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		return saveOrchestratorCatalogTx(ctx, tx, update)
	})
}

// saveOrchestratorDefaultTx updates a remembered default guarded by backend binding and static baseline.
func saveOrchestratorDefaultTx(ctx context.Context, tx *sql.Tx, update uc.OrchestratorDefaultUpdate) error {
	if update.Configuration == "" || update.Selection.Model == "" {
		return nil
	}
	const query = `UPDATE managed_orchestrator_state
 SET default_model=?,default_thinking=?
 WHERE configuration=? AND backend_binding=? AND static_model=? AND static_thinking=?`
	_, err := tx.ExecContext(
		ctx,
		query,
		update.Selection.Model,
		update.Selection.Thinking,
		update.Configuration,
		update.BackendBinding,
		update.StaticSelection.Model,
		update.StaticSelection.Thinking,
	)
	return err
}

// saveOrchestratorCatalogTx writes a non-empty catalog snapshot guarded by backend binding and observation order.
func saveOrchestratorCatalogTx(ctx context.Context, tx *sql.Tx, update uc.OrchestratorCatalogUpdate) error {
	if update.Configuration == "" || len(update.Catalog.Models) == 0 {
		return nil
	}
	catalog := update.Catalog.Clone()
	// When a stateless probe cannot report image capability, preserve live-observed image limits
	// for models still present in the probed list while keeping ImageKnown false for new models.
	if !catalog.ImageKnown {
		if err := preserveObservedImagesTx(ctx, tx, update.Configuration, update.BackendBinding, &catalog); err != nil {
			return err
		}
	}
	raw, err := marshalCatalogSnapshot(catalog)
	if err != nil {
		return err
	}
	const query = `UPDATE managed_orchestrator_state
 SET catalog_json=?,catalog_updated_at_ms=?
 WHERE configuration=? AND backend_binding=?
  AND (catalog_updated_at_ms IS NULL OR catalog_updated_at_ms <= ?)`
	_, err = tx.ExecContext(
		ctx,
		query,
		raw,
		update.ObservedAtMS,
		update.Configuration,
		update.BackendBinding,
		update.ObservedAtMS,
	)
	return err
}

// preserveObservedImagesTx copies previously live-observed image limits and known text-only
// status for models retained in catalog while keeping genuinely new models unobserved.
func preserveObservedImagesTx(
	ctx context.Context,
	tx *sql.Tx,
	configuration, backendBinding string,
	catalog *chat.CatalogSnapshot,
) error {
	prior, found, err := readOrchestratorStateTx(ctx, tx, configuration)
	if err != nil || !found || prior.BackendBinding != backendBinding ||
		(!prior.Catalog.ImageKnown && len(prior.Catalog.Images) == 0) {
		return err
	}
	var priorModels map[string]struct{}
	if prior.Catalog.ImageKnown && len(prior.Catalog.Models) > 0 {
		priorModels = make(map[string]struct{}, len(prior.Catalog.Models))
		for _, m := range prior.Catalog.Models {
			priorModels[m.Name] = struct{}{}
		}
	}
	merged := maps.Clone(catalog.Images)
	for _, m := range catalog.Models {
		if _, already := merged[m.Name]; already {
			continue
		}
		limits, had := prior.Catalog.Images[m.Name]
		if !had {
			if _, known := priorModels[m.Name]; !known {
				continue
			}
			limits = chat.ImageLimits{
				Supported:     false,
				MaxPerMessage: mo.None[int32](),
				MaxPerRequest: mo.None[int32](),
			}
		}
		if merged == nil {
			merged = make(map[string]chat.ImageLimits)
		}
		merged[m.Name] = limits
	}
	catalog.Images = merged
	return nil
}
