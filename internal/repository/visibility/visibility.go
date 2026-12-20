// Package visibility builds workspace-scoped delegation-chain SQL filters for operator queries.
package visibility

import (
	"fmt"
	"strings"

	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

const (
	// sessionOrchestratorExpr identifies the owning orchestrator of a sessions row aliased as s.
	sessionOrchestratorExpr = "s.orchestrator_id"

	// runOrchestratorExpr identifies the owning orchestrator of a delegated workflow_runs row
	// joined with sessions executor. Standalone runs (executor.orchestrator_id IS NULL) match
	// strictly by their own workspace origin.
	runOrchestratorExpr = "executor.orchestrator_id"

	// chainVisibilityTemplate expands matching orchestrators downward through parent_session_id using UNION
	// so every orchestrator ID is visited at most once even if corrupted data forms a cycle.
	chainVisibilityTemplate = `((%s) OR %s IN (` +
		`WITH RECURSIVE matching(id) AS (` +
		` SELECT o.id FROM orchestrators o` +
		` LEFT JOIN sessions p ON p.id=o.parent_session_id` +
		` WHERE (%s) OR (%s) OR (` +
		`o.parent_session_id IS NULL AND o.physical_cwd IS NULL AND EXISTS (` +
		`SELECT 1 FROM workflow_runs w WHERE w.orchestrator_id=o.id AND (%s)` +
		`))` +
		` UNION` +
		` SELECT o.id FROM matching m` +
		` JOIN sessions p ON p.orchestrator_id=m.id` +
		` JOIN orchestrators o ON o.parent_session_id=p.id` +
		`) SELECT id FROM matching))`
)

// SessionVisibilityFilter builds a WHERE predicate on sessions aliased as s,
// matching direct workspace scope or any ancestor in the delegation chain.
func SessionVisibilityFilter(scope operator.Scope) (predicate string, args []any) {
	return visibilityFilter(scope, sessionOrchestratorExpr)
}

// RunVisibilityFilter builds a WHERE predicate on workflow_runs aliased as s
// joined with sessions executor, matching direct workspace scope or any ancestor in the delegation chain.
func RunVisibilityFilter(scope operator.Scope) (predicate string, args []any) {
	return visibilityFilter(scope, runOrchestratorExpr)
}

// UnarchivedOwner excludes work owned by an archived root. The expression must be static SQL.
func UnarchivedOwner(ownerExpression string) string {
	return `NOT EXISTS (SELECT 1 FROM task_owners own JOIN orchestrators root ON root.id=own.task_id
 WHERE own.owner_id=` + ownerExpression + ` AND root.archived_at_ms IS NOT NULL)`
}

// visibilityFilter builds a SQL predicate matching initiator and workspace-chain visibility for scope.
func visibilityFilter(scope operator.Scope, orchestratorExpr string) (predicate string, args []any) {
	var filters []string
	if initiator, ok := scope.Initiator.Get(); ok {
		filters = append(filters, `s.initiator=?`)
		args = append(args, initiator)
	}
	if scope.GitCommonDir.IsSome() || scope.Root.IsSome() {
		selfPred, selfArgs := locationFilter("s", scope)
		orchPred, orchArgs := locationFilter("o", scope)
		parentPred, parentArgs := locationFilter("p", scope)
		runPred, runArgs := locationFilter("w", scope)
		filters = append(filters, fmt.Sprintf(
			chainVisibilityTemplate,
			selfPred,
			orchestratorExpr,
			orchPred,
			parentPred,
			runPred,
		))
		args = append(args, selfArgs...)
		args = append(args, orchArgs...)
		args = append(args, parentArgs...)
		args = append(args, runArgs...)
	}
	if len(filters) == 0 {
		return "1", nil
	}
	return strings.Join(filters, " AND "), args
}

// locationFilter builds a SQL predicate constraining the aliased row to scope's git repository and root directory.
func locationFilter(alias string, scope operator.Scope) (predicate string, args []any) {
	var filters []string
	if dir, ok := scope.GitCommonDir.Get(); ok {
		filters = append(filters, alias+`.git_common_dir=?`)
		args = append(args, dir)
	}
	if root, ok := scope.Root.Get(); ok {
		if root == "/" {
			filters = append(filters, `substr(`+alias+`.physical_cwd,1,1)='/'`)
		} else {
			filters = append(filters, `(`+alias+`.physical_cwd COLLATE BINARY = ? OR
 (`+alias+`.physical_cwd COLLATE BINARY >= ? AND `+alias+`.physical_cwd COLLATE BINARY < ?))`)
			args = append(args, root, root+"/", root+"0")
		}
	}
	return strings.Join(filters, " AND "), args
}
