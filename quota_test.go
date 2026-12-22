package main

import (
	"context"
	"errors"
	"testing"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func findBucket(resp pluginapi.QuotaFetchResponse, window string) (pluginapi.QuotaBucket, bool) {
	for _, g := range resp.Groups {
		for _, b := range g.Buckets {
			if b.Window == window {
				return b, true
			}
		}
	}
	return pluginapi.QuotaBucket{}, false
}

func TestQuotaLocalAccountingWindowsAndCard(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 34, 0, 0, time.UTC)
	cfg := mustConfig(t, `
quota:
  cache_ttl: 60s
  limits:
    5h:
      requests: 2
      tokens: 100
    daily:
      tokens: 1000
`)
	q := newQuotaProvider(cfg, func() time.Time { return now })
	storage := testAuthStorage(t, "sk-test-fixture", nil)
	req := pluginapi.QuotaFetchRequest{AuthID: "auth-1", Provider: providerID, StorageJSON: storage}

	initial, err := q.FetchQuota(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if v := providerkit.CheckCard(initial); len(v) > 0 {
		t.Fatalf("initial card violations: %v", v)
	}
	if len(initial.Summary) != 2 || len(initial.Groups) != 1 || len(initial.Groups[0].Buckets) != 3 {
		t.Fatalf("initial shape = %#v", initial)
	}

	q.HandleUsage(context.Background(), pluginapi.UsageRecord{AuthID: "auth-1", Provider: providerID, RequestedAt: now, Detail: pluginapi.UsageDetail{InputTokens: 10, OutputTokens: 20, TotalTokens: 30}})
	q.HandleUsage(context.Background(), pluginapi.UsageRecord{AuthID: "auth-1", Provider: providerID, RequestedAt: now, Detail: pluginapi.UsageDetail{InputTokens: 20, OutputTokens: 30, TotalTokens: 50}})
	q.HandleUsage(context.Background(), pluginapi.UsageRecord{AuthID: "auth-1", Provider: providerID, RequestedAt: now, Failed: true, Detail: pluginapi.UsageDetail{TotalTokens: 999}})
	// Records for other providers are ignored.
	q.HandleUsage(context.Background(), pluginapi.UsageRecord{AuthID: "auth-1", Provider: "other-provider", RequestedAt: now, Detail: pluginapi.UsageDetail{TotalTokens: 500}})

	resp, err := q.FetchQuota(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if violations := providerkit.CheckCard(resp); len(violations) > 0 {
		t.Fatalf("card violations: %v", violations)
	}
	if resp.Summary[0].Key != "tracked_requests" || resp.Summary[0].Value != 3 {
		t.Fatalf("tracked requests = %#v", resp.Summary[0])
	}
	if resp.Summary[1].Key != "tracked_tokens" || resp.Summary[1].Value != 80 {
		t.Fatalf("tracked tokens = %#v", resp.Summary[1])
	}
	b, ok := findBucket(resp, "5h requests")
	if !ok || b.RemainingFraction != 0 || b.ResetTime != "2026-12-23T15:00:00Z" || b.Description != "" {
		t.Fatalf("5h requests bucket = %#v", b)
	}
	b, ok = findBucket(resp, "5h tokens")
	if !ok || b.RemainingFraction < 0.199 || b.RemainingFraction > 0.201 || b.ResetTime != "2026-12-23T15:00:00Z" {
		t.Fatalf("5h tokens bucket = %#v", b)
	}
	b, ok = findBucket(resp, "daily tokens")
	if !ok || b.RemainingFraction < 0.919 || b.RemainingFraction > 0.921 || b.ResetTime != "2026-12-24T00:00:00Z" {
		t.Fatalf("daily tokens bucket = %#v", b)
	}
	if _, ok := findBucket(resp, "daily requests"); ok {
		t.Fatal("daily requests bucket should not exist")
	}

	// Invalidated cache must reflect the next usage immediately.
	q.HandleUsage(context.Background(), pluginapi.UsageRecord{AuthID: "auth-1", Provider: providerID, RequestedAt: now, Detail: pluginapi.UsageDetail{TotalTokens: 10}})
	after, err := q.FetchQuota(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if after.Summary[0].Value != 4 || after.Summary[1].Value != 90 {
		t.Fatalf("cache invalidation failed: %#v", after.Summary)
	}
}

func TestQuotaPerAuthLimitsAndNoLimitsSummaryOnly(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 34, 0, 0, time.UTC)
	cfg := mustConfig(t, `
quota:
  limits:
    daily:
      requests: 10
      tokens: 1000
`)
	q := newQuotaProvider(cfg, func() time.Time { return now })
	storage := testAuthStorage(t, "sk-test-fixture", map[string]any{
		"quota_limits": map[string]any{
			"daily": map[string]any{"requests": 5},
		},
	})
	resp, err := q.FetchQuota(context.Background(), pluginapi.QuotaFetchRequest{AuthID: "auth-override", Provider: providerID, StorageJSON: storage})
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := findBucket(resp, "daily requests"); !ok || b.RemainingFraction != 1 {
		t.Fatalf("daily requests override = %#v", b)
	}
	if _, ok := findBucket(resp, "daily tokens"); ok {
		t.Fatal("per-auth override should replace the whole window spec")
	}
	if violations := providerkit.CheckCard(resp); len(violations) > 0 {
		t.Fatalf("card violations: %v", violations)
	}

	plainCfg := mustConfig(t, "")
	plain := newQuotaProvider(plainCfg, func() time.Time { return now })
	plainStorage := testAuthStorage(t, "sk-test-fixture", nil)
	resp, err = plain.FetchQuota(context.Background(), pluginapi.QuotaFetchRequest{AuthID: "auth-plain", Provider: providerID, StorageJSON: plainStorage})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Groups) != 0 || len(resp.Summary) != 2 {
		t.Fatalf("no-limit response should be summary-only: %#v", resp)
	}
	if violations := providerkit.CheckCard(resp); len(violations) > 0 {
		t.Fatalf("summary card violations: %v", violations)
	}

	disabled := newQuotaProvider(mustConfig(t, "quota:\n  enabled: false\n"), func() time.Time { return now })
	_, err = disabled.FetchQuota(context.Background(), pluginapi.QuotaFetchRequest{AuthID: "auth-plain", Provider: providerID, StorageJSON: plainStorage})
	var pe *pluginabi.Error
	if !errors.As(err, &pe) || pe.Code != "quota_disabled" {
		t.Fatalf("disabled quota error = %v", err)
	}
	if _, err := disabled.ResetQuota(context.Background(), pluginapi.QuotaResetRequest{}); err == nil {
		t.Fatal("ResetQuota should be unsupported")
	}
	desc, err := disabled.DescribeQuota(context.Background(), pluginapi.QuotaDescribeRequest{})
	if err != nil || desc.SupportsReset || len(desc.SupportedProviders) != 1 || desc.SupportedProviders[0] != providerID {
		t.Fatalf("describe quota = %#v (%v)", desc, err)
	}
}

func TestQuotaWindows(t *testing.T) {
	loc := time.FixedZone("UTC+3", 3*3600)
	at := time.Date(2026, 12, 23, 15, 34, 0, 0, loc) // Wednesday 12:34 UTC
	checks := map[string]string{
		"5h":      "2026-12-23T10:00:00Z",
		"daily":   "2026-12-23T00:00:00Z",
		"weekly":  "2026-12-21T00:00:00Z",
		"monthly": "2026-12-01T00:00:00Z",
	}
	for window, want := range checks {
		if got := windowStart(window, at).Format(time.RFC3339); got != want {
			t.Errorf("%s start = %s, want %s", window, got, want)
		}
	}
	if got := windowReset("5h", at).Format(time.RFC3339); got != "2026-12-23T15:00:00Z" {
		t.Errorf("5h reset = %s", got)
	}
	if got := windowReset("monthly", at).Format(time.RFC3339); got != "2027-01-01T00:00:00Z" {
		t.Errorf("monthly reset = %s", got)
	}
	if got := remainingFraction(10, 3); got != 0.7 {
		t.Errorf("remainingFraction = %v", got)
	}
	if remainingFraction(10, 20) != 0 || remainingFraction(10, -5) != 1 {
		t.Errorf("remainingFraction clamping failed")
	}
}
