package main

import (
	"reflect"
	"testing"
)

func TestParseConfigDefaultsAndLimits(t *testing.T) {
	cfg := mustConfig(t, `
region: eu-central-1
excluded_models: ["qwen3-vl-*", "qwencloud/qwen4-*"]
quota:
  cache_ttl: 30s
  limits:
    5h:
      requests: 10
      tokens: 1000
    daily:
      requests: 100
thinking:
  enable_thinking: true
  reasoning_effort: low
`)
	if cfg.Region != "eu-central-1" {
		t.Fatalf("region = %q", cfg.Region)
	}
	if len(cfg.ExcludedModels) != 2 || cfg.ExcludedModels[0] != "qwen3-vl-*" || cfg.ExcludedModels[1] != "qwen4-*" {
		t.Fatalf("excluded = %#v", cfg.ExcludedModels)
	}
	if cfg.QuotaCacheTTL.String() != "30s" {
		t.Fatalf("cache ttl = %v", cfg.QuotaCacheTTL)
	}
	if cfg.QuotaLimits["5h"].Requests != 10 || cfg.QuotaLimits["5h"].Tokens != 1000 || cfg.QuotaLimits["daily"].Requests != 100 {
		t.Fatalf("limits = %#v", cfg.QuotaLimits)
	}
	if cfg.Thinking.EnableThinking == nil || !*cfg.Thinking.EnableThinking || cfg.Thinking.ReasoningEffort != "low" {
		t.Fatalf("thinking = %#v", cfg.Thinking)
	}
	if cfg.RefreshTTL.String() != "10m0s" || cfg.FetchTimeout.String() != "15s" {
		t.Fatalf("unexpected defaults: %v %v", cfg.RefreshTTL, cfg.FetchTimeout)
	}
}

func TestParseConfigRejectsInvalid(t *testing.T) {
	cases := []string{
		"region: bad region!",
		"payg_base_url: http://example.com/v1",
		"token_plan_catalog_url: http://example.com/cli/api.json",
		"payg_base_url: https://user:pass@example.com/v1",
		"refresh_ttl: 0s",
		"fetch_timeout: -1s",
		"excluded_models: ['[bad']",
		"quota:\n  limits:\n    hourly:\n      requests: 1",
		"quota:\n  limits:\n    daily:\n      requests: -1",
		"thinking:\n  reasoning_effort: low\n  thinking_budget: 10",
		"unknown_field: true",
		"model_overrides:\n  qwen3.8-max:\n    context_length: -1",
	}
	for _, raw := range cases {
		if _, err := parseConfig([]byte(raw)); err == nil {
			t.Errorf("parseConfig(%q) succeeded, want error", raw)
		}
	}
}

func TestParseConfigAcceptsHostPriorityAndStore(t *testing.T) {
	cfg, err := parseConfig([]byte("enabled: true\npriority: 7\nregion: us-east-1\nstore:\n  id: qwen-alibaba\n  version: 0.2.0\n  release-tag: v0.2.0\n  tags: [Provider]\n"))
	if err != nil {
		t.Fatalf("host-injected priority/store rejected: %v", err)
	}
	if !cfg.Enabled || cfg.Region != "us-east-1" {
		t.Fatalf("unexpected config: %#v", cfg)
	}
	if !configsEquivalent([]byte("priority: 1\n"), []byte("priority: 2\n")) {
		t.Fatal("host-only priority should not affect plugin config equivalence")
	}
	if !configsEquivalent([]byte(""), []byte("enabled: true\npriority: 0\n")) {
		t.Fatal("empty config and default host config should be equivalent")
	}
}

func TestConfigEquivalent(t *testing.T) {
	a := []byte("region: ap-southeast-1\nquota:\n  limits:\n    5h:\n      requests: 1\n")
	b := []byte("quota:\n  limits:\n    5h:\n      requests: 1\nregion: ap-southeast-1\n")
	c := []byte("region: us-east-1\n")
	if !configsEquivalent(a, b) {
		t.Fatal("equivalent configs reported different")
	}
	if configsEquivalent(a, c) {
		t.Fatal("different configs reported equivalent")
	}
	if configsEquivalent(a, []byte("region: [")) {
		t.Fatal("invalid config reported equivalent")
	}
}

func TestParseAuthPlanInferenceAndValidation(t *testing.T) {
	cfg := mustConfig(t, "")
	auth, err := parseAuthConfig(cfg, testAuthStorage(t, "sk-sp-test-fixture", nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Plan != planTokenPlan || auth.Edition != "PERSONAL" || auth.Region != "ap-southeast-1" {
		t.Fatalf("unexpected token plan auth: %#v", auth)
	}
	if auth.chatCompletionsURL() != "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1/chat/completions" {
		t.Fatalf("token url = %s", auth.chatCompletionsURL())
	}

	auth, err = parseAuthConfig(cfg, testAuthStorage(t, "sk-test-fixture", map[string]any{
		"region":          "us-east-1",
		"edition":         "team",
		"excluded_models": []any{"qwen3-vl-*"},
		"quota_limits":    map[string]any{"daily": map[string]any{"requests": float64(5), "tokens": "bad"}},
	}), nil)
	if err == nil {
		t.Fatal("expected invalid quota_limits tokens error")
	}

	auth, err = parseAuthConfig(cfg, testAuthStorage(t, "sk-test-fixture", map[string]any{
		"region":          "us-east-1",
		"edition":         "team",
		"excluded_models": []any{"qwen3-vl-*"},
		"quota_limits":    map[string]any{"daily": map[string]any{"requests": float64(5), "tokens": float64(50)}},
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Plan != planPayg || auth.Edition != "TEAM" || auth.Region != "us-east-1" {
		t.Fatalf("unexpected payg auth: %#v", auth)
	}
	if auth.chatCompletionsURL() != "https://dashscope-us.aliyuncs.com/compatible-mode/v1/chat/completions" {
		t.Fatalf("payg url = %s", auth.chatCompletionsURL())
	}
	if !reflect.DeepEqual(auth.Excluded, []string{"qwen3-vl-*"}) {
		t.Fatalf("excluded = %#v", auth.Excluded)
	}
	if auth.QuotaLimits["daily"].Requests != 5 || auth.QuotaLimits["daily"].Tokens != 50 {
		t.Fatalf("quota limits = %#v", auth.QuotaLimits)
	}

	bad := []map[string]any{
		{"plan_type": "payg"},
		{"auth_kind": "setup_token"},
		{"region": "bad region"},
		{"base_url": "http://example.com/v1"},
		{"base_url": "https://user:pass@example.com/v1"},
		{"excluded_models": []any{"[bad"}},
		{"reasoning_effort": "extreme"},
		{"thinking_budget": 0},
		{"quota_limits": map[string]any{"hourly": map[string]any{"requests": 1}}},
	}
	for _, extra := range bad {
		key := "sk-test-fixture"
		if extra["plan_type"] == "payg" {
			key = "sk-sp-test-fixture"
		}
		if _, err := parseAuthConfig(cfg, testAuthStorage(t, key, extra), nil); err == nil {
			t.Errorf("extra %#v succeeded, want error", extra)
		}
	}

	// Custom base URL permits an explicit plan even when the key prefix differs.
	auth, err = parseAuthConfig(cfg, testAuthStorage(t, "sk-sp-test-fixture", map[string]any{
		"plan_type": "payg",
		"base_url":  "http://127.0.0.1:12345/v1",
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Plan != planPayg || auth.CustomBaseURL == false || auth.chatCompletionsURL() != "http://127.0.0.1:12345/v1/chat/completions" {
		t.Fatalf("custom auth = %#v", auth)
	}

	// Metadata precedence over storage.
	auth, err = parseAuthConfig(cfg, testAuthStorage(t, "bad key with space", nil), map[string]any{"api_key": "sk-meta-test"})
	if err != nil {
		t.Fatal(err)
	}
	if auth.APIKey != "sk-meta-test" {
		t.Fatalf("metadata precedence failed: %q", auth.APIKey)
	}
}

func TestAuthThinkingMerge(t *testing.T) {
	cfg := mustConfig(t, "thinking:\n  thinking_budget: 100\n  preserve_thinking: true\n")
	auth, err := parseAuthConfig(cfg, testAuthStorage(t, "sk-test-fixture", map[string]any{
		"reasoning_effort": "high",
		"enable_thinking":  false,
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if auth.Thinking.ReasoningEffort != "high" || auth.Thinking.ThinkingBudget != nil {
		t.Fatalf("auth effort should replace inherited budget: %#v", auth.Thinking)
	}
	if auth.Thinking.PreserveThinking == nil || !*auth.Thinking.PreserveThinking || auth.Thinking.EnableThinking == nil || *auth.Thinking.EnableThinking {
		t.Fatalf("unexpected thinking merge: %#v", auth.Thinking)
	}
}
