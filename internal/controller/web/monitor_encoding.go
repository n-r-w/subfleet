package web

import (
	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// encodeMonitorEvent always emits an empty SSE ID, independent of replay or transcript state.
func encodeMonitorEvent(kind StreamEventKind, event MonitorEvent) ([]byte, error) {
	if kind == StreamEventMonitorReady {
		return formatSSEFrame("", string(kind), webapi.WebStreamMonitorReady{ConnectionId: event.ConnectionID})
	}
	if kind == StreamEventMonitorUpdate {
		items := lo.Map(event.Items, func(item MonitorItem, _ int) webapi.WebMonitorItem {
			return webapi.WebMonitorItem{
				Key:     item.Key,
				State:   webapi.WebMonitorState(item.State),
				Dirty:   item.Dirty,
				Reason:  optionalStringPtr(item.Reason),
				Message: optionalStringPtr(item.Message),
			}
		})
		return formatSSEFrame("", string(kind), webapi.WebStreamMonitorUpdate{
			Revision: event.Revision,
			Items:    items,
		})
	}
	items := lo.Map(event.Removed, func(item MonitorRemoved, _ int) webapi.WebMonitorRemovedItem {
		return webapi.WebMonitorRemovedItem{
			Kind:       webapi.WebMonitorRemovedKind(item.Kind),
			ProjectKey: optionalStringPtr(item.ProjectKey),
			WorktreeId: optionalStringPtr(item.WorktreeID),
			TaskId:     optionalStringPtr(item.TaskID),
			SessionId:  optionalStringPtr(item.SessionID),
		}
	})
	return formatSSEFrame("", string(kind), webapi.WebStreamMonitorRemoved{Items: items})
}
