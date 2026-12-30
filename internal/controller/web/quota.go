package web

import (
	"context"
	"errors"
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/quota"
)

// errQuotaUnavailable indicates the quota use case is not configured.
var errQuotaUnavailable = errors.New("quota service is unavailable")

// GetWebQuota returns cached subscription quota at the requested detail level.
func (s *Service) GetWebQuota(
	ctx context.Context,
	req webapi.GetWebQuotaRequestObject,
) (webapi.GetWebQuotaResponseObject, error) {
	if s.quota == nil {
		return webapi.GetWebQuota500JSONResponse{Error: errQuotaUnavailable.Error()}, nil
	}
	detail := lo.FromPtr(req.Params.Detail)
	view, err := s.quota.GetQuota(ctx, detail)
	if err == nil {
		return webapi.GetWebQuota200JSONResponse(mapQuotaView(&view, detail)), nil
	}
	return webapi.GetWebQuota500JSONResponse{Error: err.Error()}, nil
}

// RefreshWebQuota accepts a request for asynchronous quota refresh.
func (s *Service) RefreshWebQuota(
	ctx context.Context,
	_ webapi.RefreshWebQuotaRequestObject,
) (webapi.RefreshWebQuotaResponseObject, error) {
	if s.quota == nil {
		return webapi.RefreshWebQuota500JSONResponse{Error: errQuotaUnavailable.Error()}, nil
	}
	err := s.quota.RefreshQuota(ctx)
	if err == nil {
		return webapi.RefreshWebQuota202Response{}, nil
	}
	return webapi.RefreshWebQuota500JSONResponse{Error: err.Error()}, nil
}

// mapQuotaView projects preferences and cached quota without leaking detail into summary reads.
func mapQuotaView(view *QuotaView, detail bool) webapi.WebQuotaResponse {
	subscriptions := make([]webapi.WebQuotaSubscription, len(view.Subscriptions))
	for i := range view.Subscriptions {
		subscriptions[i] = mapQuotaSubscription(&view.Subscriptions[i], detail)
	}
	return webapi.WebQuotaResponse{
		DisplayMode:           webapi.WebQuotaDisplayMode(view.DisplayMode),
		UpdatedAt:             quotaTimestamp(view.UpdatedAt),
		Refreshing:            view.Refreshing,
		DisabledSubscriptions: append([]string{}, view.DisabledSubscriptions...),
		Subscriptions:         subscriptions,
	}
}

// mapQuotaSubscription populates group data and diagnostics only for detail reads.
func mapQuotaSubscription(view *QuotaSubscriptionView, detail bool) webapi.WebQuotaSubscription {
	result := webapi.WebQuotaSubscription{
		Id:             view.ID,
		Name:           view.Name,
		ShortName:      view.ShortName,
		Enabled:        view.Enabled,
		Plan:           view.Plan.ToPointer(),
		UpdatedAt:      quotaTimestamp(view.UpdatedAt),
		HasError:       view.HasError,
		SummaryWindows: mapQuotaWindows(view.SummaryWindows),
		Credits:        nil,
		Error:          nil,
		Groups:         nil,
	}
	if detail {
		if credits, ok := view.Credits.Get(); ok {
			result.Credits = &webapi.WebQuotaCredits{
				Unlimited: credits.Unlimited,
				Balance:   credits.Balance.ToPointer(),
			}
		}
		result.Error = view.Error.ToPointer()
		groups := make([]webapi.WebQuotaGroup, len(view.Groups))
		for i, group := range view.Groups {
			groups[i] = webapi.WebQuotaGroup{
				Name:        group.Name,
				Description: group.Description.ToPointer(),
				Windows:     mapQuotaWindows(group.Windows),
			}
		}
		result.Groups = &groups
	}
	return result
}

// mapQuotaWindows maps quota measurements while omitting unreported duration and reset time.
func mapQuotaWindows(windows []quota.Window) []webapi.WebQuotaWindow {
	result := make([]webapi.WebQuotaWindow, len(windows))
	for i, window := range windows {
		seconds := int64(window.Duration / time.Second)
		//nolint:gosec // Domain percentages are bounded to 0..100.
		remaining := int32(window.RemainingPercent)
		result[i] = webapi.WebQuotaWindow{
			Key:              window.Key,
			Label:            window.Label,
			DurationSeconds:  mo.TupleToOption(seconds, window.Duration > 0).ToPointer(),
			RemainingPercent: remaining,
			ResetAt:          quotaTimestamp(window.ResetAt),
		}
	}
	return result
}

// quotaTimestamp encodes a known timestamp without losing sub-second precision.
func quotaTimestamp(value mo.Option[time.Time]) *string {
	if timestamp, ok := value.Get(); ok {
		return new(timestamp.Format(time.RFC3339Nano))
	}
	return nil
}
