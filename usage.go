package main

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

var quotaWindows = []string{"5h", "daily", "weekly", "monthly"}

type usageCounter struct {
	Requests int64
	Tokens   int64
}

type windowCounter struct {
	Start    time.Time
	Requests int64
	Tokens   int64
}

type accounting struct {
	mu      sync.Mutex
	now     func() time.Time
	totals  map[string]usageCounter
	windows map[string]map[string]*windowCounter
}

func newAccounting(now func() time.Time) *accounting {
	if now == nil {
		now = time.Now
	}
	return &accounting{now: now, totals: map[string]usageCounter{}, windows: map[string]map[string]*windowCounter{}}
}

func windowStart(window string, now time.Time) time.Time {
	now = now.UTC()
	y, m, d := now.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	switch window {
	case "5h":
		return dayStart.Add(now.Sub(dayStart) / (5 * time.Hour) * (5 * time.Hour))
	case "daily":
		return dayStart
	case "weekly":
		offset := (int(dayStart.Weekday()) + 6) % 7 // Monday = 0
		return dayStart.AddDate(0, 0, -offset)
	case "monthly":
		return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
	default:
		return dayStart
	}
}

func windowReset(window string, now time.Time) time.Time {
	start := windowStart(window, now)
	switch window {
	case "5h":
		return start.Add(5 * time.Hour)
	case "daily":
		return start.AddDate(0, 0, 1)
	case "weekly":
		return start.AddDate(0, 0, 7)
	case "monthly":
		return start.AddDate(0, 1, 0)
	default:
		return start.AddDate(0, 0, 1)
	}
}

func (a *accounting) record(authID string, at time.Time, failed bool, detail pluginapi.UsageDetail) {
	if authID == "" {
		return
	}
	if at.IsZero() {
		at = a.now()
	}
	at = at.UTC()
	tokens := detail.TotalTokens
	if tokens <= 0 {
		tokens = detail.InputTokens + detail.OutputTokens
	}
	if tokens <= 0 {
		tokens = detail.ReasoningTokens
	}
	if tokens < 0 {
		tokens = 0
	}
	if failed {
		// Failed calls still consume a request slot but report no tokens.
		tokens = 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	total := a.totals[authID]
	total.Requests++
	total.Tokens += tokens
	a.totals[authID] = total
	byWindow := a.windows[authID]
	if byWindow == nil {
		byWindow = map[string]*windowCounter{}
		a.windows[authID] = byWindow
	}
	for _, window := range quotaWindows {
		start := windowStart(window, at)
		w := byWindow[window]
		if w == nil || !w.Start.Equal(start) {
			w = &windowCounter{Start: start}
			byWindow[window] = w
		}
		w.Requests++
		w.Tokens += tokens
	}
}

type usageSnapshot struct {
	Total   usageCounter
	Windows map[string]usageCounter
}

func (a *accounting) snapshot(authID string, now time.Time) usageSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := usageSnapshot{Total: a.totals[authID], Windows: map[string]usageCounter{}}
	byWindow := a.windows[authID]
	for _, window := range quotaWindows {
		wantStart := windowStart(window, now)
		if w := byWindow[window]; w != nil && w.Start.Equal(wantStart) {
			out.Windows[window] = usageCounter{Requests: w.Requests, Tokens: w.Tokens}
		}
	}
	return out
}

type quotaProvider struct {
	cfg              *config
	acct             *accounting
	cache            *providerkit.CachedQuota
	controlForRegion func(region string) *controlClient
	aliyunForAuth    func(region, site string) *aliyunClient
}

func newQuotaProvider(cfg *config, now func() time.Time) *quotaProvider {
	p := &quotaProvider{cfg: cfg, acct: newAccounting(now), controlForRegion: newControlClient, aliyunForAuth: newAliyunClient}
	p.cache = providerkit.NewCachedQuotaWithTTL(providerID, "QwenCloud", func(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
		return p.fetchLocal(ctx, req)
	}, cfg.QuotaCacheTTL)
	return p
}

func (p *quotaProvider) Identifier() string { return providerID }

func (p *quotaProvider) DescribeQuota(context.Context, pluginapi.QuotaDescribeRequest) (pluginapi.QuotaDescribeResponse, error) {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{providerID},
		DisplayName:        "Qwen/Alibaba Cloud (local usage)",
		SupportsReset:      false,
	}, nil
}

func (p *quotaProvider) FetchQuota(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	if !p.cfg.QuotaEnabled {
		return pluginapi.QuotaFetchResponse{}, &pluginabi.Error{Code: "quota_disabled", Message: "local usage tracking is disabled in plugin configuration", HTTPStatus: 404}
	}
	return p.cache.FetchQuota(ctx, req)
}

func (p *quotaProvider) ResetQuota(context.Context, pluginapi.QuotaResetRequest) (pluginapi.QuotaResetResponse, error) {
	return pluginapi.QuotaResetResponse{}, &pluginabi.Error{Code: "reset_unsupported", Message: "this quota provider does not support resets", HTTPStatus: 400}
}

func (p *quotaProvider) HandleUsage(_ context.Context, record pluginapi.UsageRecord) {
	if record.Provider != "" || record.ExecutorType != "" || record.AuthType != "" {
		matches := strings.EqualFold(record.Provider, providerID) ||
			strings.EqualFold(record.Provider, legacyProviderID) ||
			strings.EqualFold(record.ExecutorType, providerID) ||
			strings.EqualFold(record.ExecutorType, legacyProviderID) ||
			strings.EqualFold(record.AuthType, providerID) ||
			strings.EqualFold(record.AuthType, legacyProviderID)
		if !matches {
			return
		}
	}
	authID := strings.TrimSpace(record.AuthID)
	if authID == "" {
		authID = strings.TrimSpace(record.AuthIndex)
	}
	if authID == "" {
		return
	}
	at := record.RequestedAt
	p.acct.record(authID, at, record.Failed, record.Detail)
	p.cache.Invalidate(authID)
}

func (p *quotaProvider) fetchLocal(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	auth, err := parseAuthConfig(p.cfg, req.StorageJSON, req.Metadata)
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	now := p.acct.now().UTC()
	if auth.OAuthAccessToken != "" && !oauthTokenExpired(auth.OAuthExpiresAt, now) {
		if auth.OAuthProvider == "alibaba" {
			client := p.aliyunClientForAuth(auth.Region, auth.OAuthSite)
			windows, fetchErr := client.FetchTokenPlanUsage(ctx, auth.OAuthAccessToken)
			if fetchErr == nil && len(windows) > 0 {
				return formatAliyunQuota(windows), nil
			}
		} else {
			client := p.controlClientForRegion(auth.Region)
			official, fetchErr := client.FetchPersonalQuota(ctx, auth.OAuthAccessToken)
			if fetchErr == nil {
				return formatOfficialQuota(official), nil
			}
		}
	}
	authID := strings.TrimSpace(req.AuthID)
	if authID == "" {
		authID = strings.TrimSpace(req.AuthIndex)
	}
	snap := p.acct.snapshot(authID, now)
	limits := mergeLimits(p.cfg.QuotaLimits, auth.QuotaLimits)

	planName := "Pay-as-you-go"
	if auth.Plan == planTokenPlan {
		edition := "Personal"
		if auth.Edition == "TEAM" {
			edition = "Team"
		}
		planName = "Token Plan (" + edition + ")"
	}
	resp := pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: planName, TierName: planName},
		Summary: []pluginapi.QuotaMetric{
			{Key: "tracked_requests", Label: "Tracked requests", Value: float64(snap.Total.Requests)},
			{Key: "tracked_tokens", Label: "Tracked tokens", Value: float64(snap.Total.Tokens)},
		},
	}

	buckets := make([]pluginapi.QuotaBucket, 0, 8)
	for _, window := range quotaWindows {
		spec := limits[window]
		if spec.Requests <= 0 && spec.Tokens <= 0 {
			continue
		}
		usage := snap.Windows[window]
		reset := windowReset(window, now).Format(time.RFC3339)
		if spec.Requests > 0 {
			buckets = append(buckets, providerkit.NewQuotaBucket(window+" requests", remainingFraction(spec.Requests, usage.Requests), reset))
		}
		if spec.Tokens > 0 {
			buckets = append(buckets, providerkit.NewQuotaBucket(window+" tokens", remainingFraction(spec.Tokens, usage.Tokens), reset))
		}
	}
	if len(buckets) > 0 {
		resp.Groups = []pluginapi.QuotaGroup{{DisplayName: "Local usage limits", Buckets: buckets}}
	}
	return resp, nil
}

func (p *quotaProvider) controlClientForRegion(region string) *controlClient {
	if p.controlForRegion != nil {
		return p.controlForRegion(region)
	}
	return newControlClient(region)
}

func (p *quotaProvider) aliyunClientForAuth(region, site string) *aliyunClient {
	if p.aliyunForAuth != nil {
		return p.aliyunForAuth(region, site)
	}
	return newAliyunClient(site, region)
}

func oauthTokenExpired(expiresAt string, now time.Time) bool {
	expiresAt = strings.TrimSpace(expiresAt)
	if expiresAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return false
	}
	return now.After(t.Add(-time.Minute))
}

func formatOfficialQuota(pq *personalQuota) pluginapi.QuotaFetchResponse {
	if pq == nil || !pq.Subscription.Active {
		return pluginapi.QuotaFetchResponse{
			Subscription: &pluginapi.QuotaSubscription{Plan: "No Active Personal Token Plan"},
		}
	}
	buckets := make([]pluginapi.QuotaBucket, 0, len(pq.Windows))
	for _, w := range pq.Windows {
		remaining := math.Round((1-w.UsedRatio)*10000) / 10000
		if remaining < 0 {
			remaining = 0
		}
		if remaining > 1 {
			remaining = 1
		}
		reset := ""
		if w.ResetTimeMs > 0 {
			reset = time.UnixMilli(w.ResetTimeMs).UTC().Format(time.RFC3339)
		}
		buckets = append(buckets, providerkit.NewQuotaBucket(w.Cycle, remaining, reset))
	}
	var summary []pluginapi.QuotaMetric
	if pq.Subscription.RemainingDays >= 0 && pq.Subscription.EndTimeMs > 0 {
		summary = append(summary, pluginapi.QuotaMetric{
			Key:    "remaining_days",
			Label:  "Plan days left",
			Value:  float64(pq.Subscription.RemainingDays),
			Unit:   "days",
			Format: "number",
		})
	}
	var groups []pluginapi.QuotaGroup
	if len(buckets) > 0 {
		groups = []pluginapi.QuotaGroup{{DisplayName: "Official Token Plan quota", Buckets: buckets}}
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{
			Plan:     "Token Plan Personal",
			TierName: tierDisplayName(pq.Subscription.SpecCode),
			TierID:   pq.Subscription.SpecCode,
		},
		Summary: summary,
		Groups:  groups,
	}
}

func remainingFraction(limit, used int64) float64 {
	if limit <= 0 {
		return 0
	}
	remaining := float64(limit-used) / float64(limit)
	if math.IsNaN(remaining) || math.IsInf(remaining, 0) {
		return 0
	}
	if remaining < 0 {
		return 0
	}
	if remaining > 1 {
		return 1
	}
	return remaining
}

var _ pluginapi.QuotaProvider = (*quotaProvider)(nil)
var _ pluginapi.UsagePlugin = (*quotaProvider)(nil)
