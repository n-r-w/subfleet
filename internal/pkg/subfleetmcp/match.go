package subfleetmcp

import (
	"cmp"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// MatchFields holds optional discriminators shared by an invocation and its counterpart.
type MatchFields struct {
	// RunID identifies the workflow run.
	RunID string
	// StageID is the destination stage when the operation supplies one.
	StageID string
	// Revision is the expected old revision for an invocation or the committed revision for a counterpart.
	Revision mo.Option[int64]
	// WorkflowID identifies the workflow definition.
	WorkflowID string
	// TargetID identifies the delegation target (session_id or target_id).
	TargetID string
}

// score counts corroborated fields, rejecting any explicit conflict.
func (f MatchFields) score(event MatchFields) (int, bool) {
	score := 0
	for _, pair := range [][2]string{
		{f.RunID, event.RunID}, {f.StageID, event.StageID}, {f.WorkflowID, event.WorkflowID}, {f.TargetID, event.TargetID},
	} {
		if pair[0] == "" || pair[1] == "" {
			continue
		}
		if pair[0] != pair[1] {
			return 0, false
		}
		score++
	}
	if expected, ok := f.Revision.Get(); ok && event.Revision.IsSome() {
		current := event.Revision.OrEmpty()
		if current <= 0 || expected != current-1 {
			return 0, false
		}
		score++
	}
	return score, true
}

// compare orders otherwise tied counterpart evidence independently of delivery order.
func (f MatchFields) compare(other MatchFields) int {
	return cmp.Or(cmp.Compare(f.RunID, other.RunID), cmp.Compare(f.StageID, other.StageID),
		cmp.Compare(f.WorkflowID, other.WorkflowID), cmp.Compare(f.TargetID, other.TargetID),
		cmp.Compare(f.Revision.OrElse(-1), other.Revision.OrElse(-1)))
}

// InvocationFact represents one native call, folded with its result when available.
type InvocationFact struct {
	// Index is the stable unique projection identity within the group.
	Index int
	// Op identifies the canonical tool operation.
	Op string
	// State identifies the invocation's observed finality.
	State WorkflowCallState
	// Fields disambiguate otherwise identical candidate operations.
	Fields MatchFields
}

// MatchInvocations matches native calls to distinct committed counterparts from the same turn or attempt.
func MatchInvocations(invocations []InvocationFact, counterparts []CounterpartFact) map[int]bool {
	indices := MatchInvocationIndices(invocations, counterparts)
	matched := make(map[int]bool, len(indices))
	for index := range indices {
		matched[index] = true
	}
	return matched
}

// MatchInvocationIndices maps matched invocation identities to counterpart slice positions.
func MatchInvocationIndices(invocations []InvocationFact, counterparts []CounterpartFact) map[int]int {
	var candidates []candidatePair
	for _, call := range invocations {
		if call.State != Pending && call.State != Succeeded {
			continue
		}
		for i, event := range counterparts {
			if call.Op == "" || call.Op != event.canonicalOp() {
				continue
			}
			if score, ok := call.Fields.score(event.Fields); ok {
				candidates = append(candidates, candidatePair{
					index:       call.Index,
					counterpart: i,
					score:       score,
					settled:     call.State == Succeeded,
					fields:      event.Fields,
				})
			}
		}
	}
	// Prefer more strongly corroborated pairs, then settled calls, then stable fact coordinates.
	slices.SortFunc(candidates, compareCandidates)
	matched := make(map[int]int)
	used := make([]bool, len(counterparts))
	for _, pair := range candidates {
		if _, present := matched[pair.index]; present || used[pair.counterpart] {
			continue
		}
		matched[pair.index] = pair.counterpart
		used[pair.counterpart] = true
	}
	return matched
}

// CounterpartFact represents one committed workflow effect or verified delegation action.
type CounterpartFact struct {
	// Op holds a workflow lifecycle kind or canonical delegation tool name.
	Op string
	// Fields record the effect or action's discriminating evidence.
	Fields MatchFields
}

// canonicalOp maps a committed effect back to the originating tool operation.
func (f CounterpartFact) canonicalOp() string {
	switch workflow.EventKind(f.Op) {
	case workflow.EventActivate, workflow.EventReplace:
		return activate
	case workflow.EventTransition:
		return transition
	case workflow.EventExit:
		return exit
	case workflow.EventInitialWorkflow:
		return ""
	default:
		if IsVerifiedDelegation(client.SubfleetServerKey, f.Op) ||
			WorkflowMutationOp(client.SubfleetServerKey, f.Op) != "" {
			return f.Op
		}
		return ""
	}
}

// candidatePair associates one invocation with one compatible counterpart.
type candidatePair struct {
	// index identifies the invocation.
	index int
	// counterpart is the counterpart's slot in the supplied group.
	counterpart int
	// score counts corroborated discriminators.
	score int
	// settled reports whether the invocation has an observed successful result.
	settled bool
	// fields supply a stable counterpart tie-break independent of input order.
	fields MatchFields
}

// compareCandidates orders matches by evidence, finality and stable coordinates.
func compareCandidates(a, b candidatePair) int {
	if a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}
	if a.settled != b.settled {
		if a.settled {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.index, b.index), a.fields.compare(b.fields))
}
