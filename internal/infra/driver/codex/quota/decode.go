package quota

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/samber/mo"

	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// Codex account authentication types reported by account/read.
const (
	accountTypeChatGPT       = "chatgpt"
	accountTypeAPIKey        = "apiKey"
	accountTypeAmazonBedrock = "amazonBedrock"
	accountTypeGCP           = "gcp"
)

// Codex rate-limit bucket, slot, duration, and label constants.
const (
	defaultLimitID     = "codex"
	primarySlotKey     = "primary"
	secondarySlotKey   = "secondary"
	unknownWindowLabel = "Window"
	fiveHourWindowKey  = "5h"
	weeklyWindowKey    = "wk"
	weeklyWindowLabel  = "Weekly"
	unknownPlanType    = "unknown"
	fiveHourMinutes    = 300
	weeklyMinutes      = 10080
	minutesPerHour     = 60
	minutesPerDay      = 24 * minutesPerHour
	unitDaysSuffix     = "d"
	unitHoursSuffix    = "h"
	unitMinutesSuffix  = "m"
)

// accountStatus classifies the result of Codex account/read.
type accountStatus uint8

// Possible outcomes of inspecting Codex account/read.
const (
	accountProceed accountStatus = iota
	accountUnauthenticated
	accountUnavailable
)

// accountReadResponse decodes the Codex account/read result payload.
type accountReadResponse struct {
	// Account holds active account metadata, or nil when signed out.
	Account *accountInfo `json:"account"`
}

// accountInfo carries the Codex authentication mode reported by account/read.
type accountInfo struct {
	// Type identifies the active Codex authentication backend.
	Type string `json:"type"`
}

// rateLimitsReadResponse decodes the Codex account/rateLimits/read result payload.
type rateLimitsReadResponse struct {
	// RateLimits holds the default single-bucket rate limit snapshot.
	RateLimits *rateLimitSnapshot `json:"rateLimits"`
	// RateLimitsByLimitID maps limit identifiers to their individual snapshots.
	RateLimitsByLimitID map[string]*rateLimitSnapshot `json:"rateLimitsByLimitId"`
}

// rateLimitsNotification decodes the Codex account/rateLimits/updated notification params.
type rateLimitsNotification struct {
	// RateLimits holds the updated bucket snapshot pushed by Codex.
	RateLimits *rateLimitSnapshot `json:"rateLimits"`
}

// rateLimitSnapshot mirrors one Codex RateLimitSnapshot JSON object.
type rateLimitSnapshot struct {
	// LimitID identifies the rate-limit bucket.
	LimitID string `json:"limitId"`
	// LimitName is the display title of the rate-limit bucket.
	LimitName string `json:"limitName"`
	// NormalModelSlug is the fallback model identifier for the bucket.
	NormalModelSlug string `json:"normalModelSlug"`
	// Primary holds the primary rate-limit window, when present.
	Primary *rateLimitWindow `json:"primary"`
	// Secondary holds the secondary rate-limit window, when present.
	Secondary *rateLimitWindow `json:"secondary"`
	// Credits holds credit availability metadata, when present.
	Credits *creditsSnapshot `json:"credits"`
	// PlanType names the subscription plan tier, when reported.
	PlanType string `json:"planType"`
}

// rateLimitWindow mirrors one Codex RateLimitWindow JSON object.
type rateLimitWindow struct {
	// UsedPercent is the required consumed share percentage reported by Codex.
	UsedPercent *int `json:"usedPercent"`
	// WindowDurationMins is the optional duration of the window in minutes.
	WindowDurationMins *int64 `json:"windowDurationMins"`
	// ResetsAt is the optional Unix timestamp in seconds when the window resets.
	ResetsAt *int64 `json:"resetsAt"`
}

// creditsSnapshot mirrors one Codex CreditsSnapshot JSON object.
type creditsSnapshot struct {
	// HasCredits reports whether a credit balance is attached to the account.
	HasCredits bool `json:"hasCredits"`
	// Unlimited reports whether credits have no cap.
	Unlimited bool `json:"unlimited"`
	// Balance holds the raw unitless numeric balance string, when present.
	Balance *string `json:"balance"`
}

// namedBucket pairs a map key (when present) with its decoded rate-limit snapshot.
type namedBucket struct {
	// key is the rateLimitsByLimitId key, or empty for a single rateLimits fallback.
	key string
	// snap is the decoded rate-limit snapshot for this bucket.
	snap *rateLimitSnapshot
}

// probeError carries a user-facing diagnostic message while preserving the raw underlying cause chain.
type probeError struct {
	// message is the user-facing error text plus any verbatim CLI diagnostic.
	message string
	// cause is the underlying runtime, transport, or JSON-RPC error chain.
	cause error
}

// Error returns the user-facing diagnostic text.
func (e *probeError) Error() string { return e.message }

// Unwrap preserves the original underlying error for inspection and structured logs.
func (e *probeError) Unwrap() error { return e.cause }

// classifyAccount interprets a Codex account/read JSON result.
func classifyAccount(raw jsontext.Value) (accountStatus, error) {
	var resp accountReadResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return accountProceed, quotauc.PermanentProbeError(fmt.Errorf("decode Codex account/read result: %w", err))
	}
	if resp.Account == nil {
		return accountUnauthenticated, nil
	}
	switch resp.Account.Type {
	case accountTypeChatGPT:
		return accountProceed, nil
	case accountTypeAPIKey, accountTypeAmazonBedrock, accountTypeGCP:
		return accountUnavailable, nil
	default:
		return accountProceed, quotauc.PermanentProbeError(
			fmt.Errorf("unsupported Codex account authentication type %q", resp.Account.Type),
		)
	}
}

// decodeRateLimitsRead decodes a Codex account/rateLimits/read JSON result into a domain snapshot.
func decodeRateLimitsRead(raw jsontext.Value, now time.Time) (domainquota.Snapshot, error) {
	var resp rateLimitsReadResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return domainquota.Snapshot{}, fmt.Errorf("decode Codex account/rateLimits/read result: %w", err)
	}
	buckets, err := selectBuckets(resp)
	if err != nil {
		return domainquota.Snapshot{}, err
	}
	multiBucket := len(buckets) > 1
	groups := make([]domainquota.Group, 0, len(buckets))
	plan := mo.None[string]()
	credits := mo.None[domainquota.Credits]()
	for _, bucket := range buckets {
		windows, winErr := decodeWindows(bucket.snap)
		if winErr != nil {
			return domainquota.Snapshot{}, winErr
		}
		id := cmp.Or(strings.TrimSpace(bucket.key), strings.TrimSpace(bucket.snap.LimitID), defaultLimitID)
		name := ""
		if multiBucket {
			name = cmp.Or(
				strings.TrimSpace(bucket.snap.LimitName),
				strings.TrimSpace(bucket.snap.NormalModelSlug),
				humanizeIdentifier(id),
			)
		}
		groups = append(groups, domainquota.Group{
			ID:          id,
			Name:        name,
			Description: mo.None[string](),
			Windows:     windows,
		})
		// Prefer the primary codex bucket (sorted first) without letting later empty buckets clear metadata.
		if plan.IsNone() {
			plan = decodePlan(bucket.snap.PlanType)
		}
		if credits.IsNone() {
			credits = decodeCredits(bucket.snap.Credits)
		}
	}
	return domainquota.Snapshot{
		UpdatedAt: now.UTC(),
		Plan:      plan,
		Credits:   credits,
		Groups:    domainquota.NormalizeGroups(groups),
	}, nil
}

// DecodeRateLimitsNotification decodes a Codex account/rateLimits/updated notification payload.
func DecodeRateLimitsNotification(
	subscriptionID string,
	raw jsontext.Value,
	observedAt time.Time,
) (quotauc.PushObservation, error) {
	var payload rateLimitsNotification
	if err := json.Unmarshal(raw, &payload); err != nil {
		return quotauc.PushObservation{}, fmt.Errorf("decode Codex rate limits notification: %w", err)
	}
	if payload.RateLimits == nil {
		return quotauc.PushObservation{}, errors.New("codex rate limits notification is missing rateLimits")
	}
	windows, err := decodeWindows(payload.RateLimits)
	if err != nil {
		return quotauc.PushObservation{}, err
	}
	plan := decodePlan(payload.RateLimits.PlanType)
	credits := decodeCredits(payload.RateLimits.Credits)
	if len(windows) == 0 && plan.IsNone() && credits.IsNone() {
		return quotauc.PushObservation{}, errors.New("codex rate limits notification has no usable quota data")
	}
	group := mo.None[domainquota.Group]()
	if len(windows) > 0 {
		id := cmp.Or(strings.TrimSpace(payload.RateLimits.LimitID), defaultLimitID)
		name := cmp.Or(
			strings.TrimSpace(payload.RateLimits.LimitName),
			strings.TrimSpace(payload.RateLimits.NormalModelSlug),
		)
		normalized := domainquota.NormalizeGroups([]domainquota.Group{{
			ID:          id,
			Name:        name,
			Description: mo.None[string](),
			Windows:     windows,
		}})
		group = mo.Some(normalized[0])
	}
	return quotauc.PushObservation{
		SubscriptionID: subscriptionID,
		ObservedAt:     observedAt.UTC(),
		Group:          group,
		Plan:           plan,
		Credits:        credits,
	}, nil
}

// selectBuckets returns ordered buckets from rateLimitsByLimitId when non-empty, or falls back to rateLimits.
func selectBuckets(resp rateLimitsReadResponse) ([]namedBucket, error) {
	if len(resp.RateLimitsByLimitID) > 0 {
		keys := slices.Collect(maps.Keys(resp.RateLimitsByLimitID))
		slices.SortFunc(keys, compareLimitKeys)
		buckets := make([]namedBucket, 0, len(keys))
		for _, key := range keys {
			snap := resp.RateLimitsByLimitID[key]
			if snap == nil {
				return nil, fmt.Errorf("codex rate limit bucket %q is null", key)
			}
			buckets = append(buckets, namedBucket{
				key:  key,
				snap: snap,
			})
		}
		return buckets, nil
	}
	if resp.RateLimits == nil {
		return nil, errors.New("codex account/rateLimits/read response contains no rate limit snapshot")
	}
	return []namedBucket{{key: "", snap: resp.RateLimits}}, nil
}

// compareLimitKeys orders the primary "codex" bucket first, then remaining keys lexically.
func compareLimitKeys(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == defaultLimitID:
		return -1
	case b == defaultLimitID:
		return 1
	default:
		return cmp.Compare(a, b)
	}
}

// decodeWindows decodes non-null primary and secondary windows from one rate-limit snapshot.
func decodeWindows(snap *rateLimitSnapshot) ([]domainquota.Window, error) {
	slots := []struct {
		key string
		win *rateLimitWindow
	}{
		{key: primarySlotKey, win: snap.Primary},
		{key: secondarySlotKey, win: snap.Secondary},
	}
	var windows []domainquota.Window
	for _, slot := range slots {
		if slot.win == nil {
			continue
		}
		decoded, err := decodeWindow(slot.key, slot.win)
		if err != nil {
			return nil, err
		}
		windows = append(windows, decoded)
	}
	return windows, nil
}

// decodeWindow validates usedPercent and maps one Codex rate-limit window into the domain model.
func decodeWindow(slotKey string, win *rateLimitWindow) (domainquota.Window, error) {
	if win.UsedPercent == nil {
		return domainquota.Window{}, fmt.Errorf("codex %s rate limit window is missing usedPercent", slotKey)
	}
	key, label, duration := decodeWindowDuration(slotKey, win.WindowDurationMins)
	resetAt := mo.None[time.Time]()
	if win.ResetsAt != nil && *win.ResetsAt > 0 {
		resetAt = mo.Some(time.Unix(*win.ResetsAt, 0).UTC())
	}
	return domainquota.Window{
		Key:              key,
		Label:            label,
		Duration:         duration,
		RemainingPercent: domainquota.PercentFromUsed(*win.UsedPercent),
		ResetAt:          resetAt,
	}, nil
}

// decodeWindowDuration derives window key, display label, and duration from windowDurationMins.
func decodeWindowDuration(slotKey string, minsPtr *int64) (key, label string, duration time.Duration) {
	if minsPtr == nil || *minsPtr <= 0 {
		return slotKey, unknownWindowLabel, 0
	}
	mins := *minsPtr
	duration = time.Duration(mins) * time.Minute
	switch {
	case mins == fiveHourMinutes:
		return fiveHourWindowKey, fiveHourWindowKey, duration
	case mins == weeklyMinutes:
		return weeklyWindowKey, weeklyWindowLabel, duration
	case mins%minutesPerDay == 0:
		text := strconv.FormatInt(mins/minutesPerDay, 10) + unitDaysSuffix
		return text, text, duration
	case mins%minutesPerHour == 0:
		text := strconv.FormatInt(mins/minutesPerHour, 10) + unitHoursSuffix
		return text, text, duration
	default:
		text := strconv.FormatInt(mins, 10) + unitMinutesSuffix
		return text, text, duration
	}
}

// decodePlan humanizes planType and omits empty or "unknown" values.
func decodePlan(raw string) mo.Option[string] {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, unknownPlanType) {
		return mo.None[string]()
	}
	return mo.Some(humanizeIdentifier(trimmed))
}

// decodeCredits extracts credit availability when unlimited or carrying a non-empty balance.
func decodeCredits(raw *creditsSnapshot) mo.Option[domainquota.Credits] {
	if raw == nil {
		return mo.None[domainquota.Credits]()
	}
	balance := ""
	if raw.Balance != nil {
		balance = strings.TrimSpace(*raw.Balance)
	}
	if !raw.Unlimited && (!raw.HasCredits || balance == "") {
		return mo.None[domainquota.Credits]()
	}
	return mo.Some(domainquota.Credits{
		Unlimited: raw.Unlimited,
		Balance:   mo.EmptyableToOption(balance),
	})
}

// humanizeIdentifier converts snake_case or kebab-case tokens into title-cased words.
func humanizeIdentifier(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '_' || r == '-' || unicode.IsSpace(r)
	})
	for i, part := range parts {
		runes := []rune(strings.ToLower(part))
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

// formatProbeError strips raw JSON-RPC wrapper text while preserving provider diagnostics and cancellation.
func formatProbeError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(err, ctxErr) {
			return err
		}
		return errors.Join(ctxErr, err)
	}
	rpcErr, ok := errors.AsType[framing.RPCError](err)
	if !ok {
		return err
	}
	message := strings.TrimSpace(rpcErr.Message)
	if detail := formatRPCErrorDetail(rpcErr.Data); detail != "" {
		if message != "" {
			message += "\n" + detail
		} else {
			message = detail
		}
	}
	return &probeError{
		message: cmp.Or(message, rpcFallbackMessage),
		cause:   err,
	}
}

// formatRPCErrorDetail extracts human-readable detail text from an optional JSON-RPC error data field.
func formatRPCErrorDetail(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() == jsontext.KindNull {
		return ""
	}
	var detail string
	if raw.Kind() == '"' && json.Unmarshal(raw, &detail) == nil {
		return strings.TrimSpace(detail)
	}
	return strings.TrimSpace(string(raw))
}
