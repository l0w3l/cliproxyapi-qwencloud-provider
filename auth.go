package main

import (
	"bytes"
	"encoding/json"
	"math"
	"net/url"
	"strings"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

type planKind string

const (
	planPayg      planKind = "payg"
	planTokenPlan planKind = "token_plan"
)

type authConfig struct {
	APIKey        string
	Plan          planKind
	Region        string
	BaseURL       string
	CustomBaseURL bool
	Edition       string
	Label         string
	Excluded      []string
	Thinking      thinkingDefaults
	QuotaLimits   map[string]LimitSpec

	OAuthAccessToken  string
	OAuthRefreshToken string
	OAuthExpiresAt    string
	OAuthClientID     string
	OAuthProvider     string
	OAuthSite         string
	Email             string
	AliyunID          string
}

func authError(message string) error {
	return &pluginabi.Error{Code: "invalid_auth", Message: message, HTTPStatus: 400}
}

func parseAuthConfig(cfg *config, storage []byte, metadata map[string]any) (*authConfig, error) {
	if cfg == nil {
		return nil, authError("plugin is not configured")
	}
	var fields map[string]any
	var err error
	if len(bytes.TrimSpace(storage)) == 0 {
		fields = make(map[string]any, len(metadata))
		for k, v := range metadata {
			fields[k] = v
		}
	} else {
		fields, err = providerkit.AuthFields(storage, metadata)
		if err != nil {
			return nil, authError("invalid auth storage")
		}
	}

	if v, ok, err := authString(fields, "type"); err != nil {
		return nil, err
	} else if ok && v != "" && !strings.EqualFold(v, providerID) && !strings.EqualFold(v, legacyProviderID) {
		return nil, authError("auth type must be qwen or qwencloud")
	}
	if v, ok, err := authString(fields, "auth_kind"); err != nil {
		return nil, err
	} else if ok && v != "" && !strings.EqualFold(v, "apikey") && !strings.EqualFold(v, "oauth") {
		return nil, authError("auth_kind must be apikey or oauth")
	}

	apiKey, ok, err := authString(fields, "api_key")
	if err != nil {
		return nil, err
	}
	if !ok || apiKey == "" {
		return nil, authError("a nonempty api_key is required")
	}
	if apiKeyBadChar.MatchString(apiKey) || len(apiKey) > 4096 {
		return nil, authError("api_key contains invalid characters")
	}

	customBase := ""
	if v, ok, err := authString(fields, "base_url"); err != nil {
		return nil, err
	} else if ok && v != "" {
		if err := validateEndpointURL(v, false, false); err != nil {
			return nil, authError("invalid base_url")
		}
		customBase = strings.TrimRight(v, "/")
		if _, err := url.Parse(customBase); err != nil {
			return nil, authError("invalid base_url")
		}
	}

	planRaw := ""
	if v, ok, err := authString(fields, "plan_type"); err != nil {
		return nil, err
	} else if ok {
		planRaw = strings.ToLower(v)
	}
	var plan planKind
	keyLooksTokenPlan := strings.HasPrefix(apiKey, "sk-sp-")
	switch planRaw {
	case "", "auto":
		if keyLooksTokenPlan {
			plan = planTokenPlan
		} else {
			plan = planPayg
		}
	case "token_plan", "token-plan", "tokenplan", "sp", "token_plan_individual", "token_plan_team":
		plan = planTokenPlan
	case "payg", "pay-as-you-go", "pay_as_you_go", "standard", "api":
		plan = planPayg
	default:
		return nil, authError("plan_type must be auto, token_plan or payg")
	}
	if customBase == "" {
		if plan == planTokenPlan && !keyLooksTokenPlan {
			return nil, authError("plan_type token_plan requires an sk-sp- API key or a custom base_url")
		}
		if plan == planPayg && keyLooksTokenPlan {
			return nil, authError("sk-sp- keys require plan_type token_plan or a custom base_url")
		}
	}

	region := cfg.Region
	if v, ok, err := authString(fields, "region"); err != nil {
		return nil, err
	} else if ok && v != "" {
		region = strings.ToLower(v)
	}
	if !regionPattern.MatchString(region) {
		return nil, authError("invalid region")
	}

	edition := "PERSONAL"
	if v, ok, err := authString(fields, "edition"); err != nil {
		return nil, err
	} else if ok && v != "" {
		switch strings.ToLower(v) {
		case "personal", "individual":
			edition = "PERSONAL"
		case "team":
			edition = "TEAM"
		default:
			return nil, authError("edition must be PERSONAL or TEAM")
		}
	}

	label := ""
	if v, ok, err := authString(fields, "label"); err != nil {
		return nil, err
	} else if ok {
		label = v
	}

	excluded, err := authExcludedModels(fields)
	if err != nil {
		return nil, err
	}

	thinking, err := authThinking(fields, cfg.Thinking)
	if err != nil {
		return nil, err
	}

	quotaLimits, err := authQuotaLimits(fields)
	if err != nil {
		return nil, err
	}

	resolvedBase := customBase
	if resolvedBase == "" {
		if plan == planTokenPlan {
			resolvedBase = strings.TrimRight(cfg.regionTemplate(cfg.TokenPlanBaseURL, region), "/")
		} else {
			template := cfg.PaygBaseURL
			if template == "" {
				resolvedBase = defaultPaygBaseURLForRegion(region)
			} else {
				resolvedBase = strings.TrimRight(cfg.regionTemplate(template, region), "/")
			}
		}
	}
	oauthToken, _, _ := authString(fields, "oauth_access_token")
	oauthRefresh, _, _ := authString(fields, "oauth_refresh_token")
	oauthExpires, _, _ := authString(fields, "oauth_expires_at")
	oauthClientID, _, _ := authString(fields, "oauth_client_id")
	oauthProvider, _, _ := authString(fields, "oauth_provider")
	oauthSource, _, _ := authString(fields, "oauth_source")
	oauthSite, _, _ := authString(fields, "oauth_site")
	email, _, _ := authString(fields, "email")
	aliyunID, _, _ := authString(fields, "aliyun_id")
	oauthProvider = strings.ToLower(strings.TrimSpace(oauthProvider))
	oauthSource = strings.ToLower(strings.TrimSpace(oauthSource))
	// oauth_provider is the host-facing auth provider key ("qwen"); our quota
	// OAuth source lives in oauth_source. Legacy files stored the source in
	// oauth_provider (possibly overwritten to "qwencloud" by the host during
	// recovery), so fall back to it and to the Alibaba client ID for migration.
	if oauthSource == "" && (oauthProvider == "qwencloud" || oauthProvider == "alibaba") {
		oauthSource = oauthProvider
	}
	if oauthSource == "" && oauthToken != "" {
		oauthSource = "qwencloud"
	}
	if oauthClientID == aliyunClientIDInternational || oauthClientID == aliyunClientIDDomestic {
		if oauthToken != "" || oauthRefresh != "" {
			oauthSource = "alibaba"
		}
	}
	if oauthSource != "" && oauthSource != "qwencloud" && oauthSource != "alibaba" {
		return nil, authError("oauth source must be qwencloud or alibaba")
	}
	oauthSite = normalizeAliyunSite(oauthSite, region)
	if oauthSource == "qwencloud" && strings.TrimSpace(oauthSite) == "" {
		oauthSite = "international"
	}
	ac := &authConfig{
		APIKey:            apiKey,
		Plan:              plan,
		Region:            region,
		BaseURL:           resolvedBase,
		CustomBaseURL:     customBase != "",
		Edition:           edition,
		Label:             label,
		Excluded:          excluded,
		Thinking:          thinking,
		QuotaLimits:       quotaLimits,
		OAuthAccessToken:  oauthToken,
		OAuthRefreshToken: oauthRefresh,
		OAuthExpiresAt:    oauthExpires,
		OAuthClientID:     oauthClientID,
		OAuthProvider:     oauthSource,
		OAuthSite:         oauthSite,
		Email:             email,
		AliyunID:          aliyunID,
	}
	if err := validateEndpointURL(ac.BaseURL, false, false); err != nil {
		return nil, authError("resolved base_url is invalid")
	}
	return ac, nil
}

func defaultPaygBaseURLForRegion(region string) string {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "ap-southeast-1":
		return "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"
	case "cn-beijing":
		return "https://dashscope.aliyuncs.com/compatible-mode/v1"
	case "us-east-1":
		return "https://dashscope-us.aliyuncs.com/compatible-mode/v1"
	case "cn-hongkong":
		return "https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1"
	default:
		r := strings.ToLower(strings.TrimSpace(region))
		if r == "" {
			r = defaultRegion
		}
		return "https://" + r + ".maas.qwencloudapi.com/compatible-mode/v1"
	}
}

func (a *authConfig) chatCompletionsURL() string {
	base := strings.TrimRight(a.BaseURL, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

func authString(fields map[string]any, name string) (string, bool, error) {
	v, exists := fields[name]
	if !exists || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", true, authError(name + " must be a string")
	}
	return strings.TrimSpace(s), true, nil
}

func authBool(fields map[string]any, name string) (*bool, error) {
	v, exists := fields[name]
	if !exists || v == nil {
		return nil, nil
	}
	b, ok := v.(bool)
	if !ok {
		return nil, authError(name + " must be boolean")
	}
	return &b, nil
}

func authInt(fields map[string]any, name string) (*int64, error) {
	v, exists := fields[name]
	if !exists || v == nil {
		return nil, nil
	}
	n, ok := numberToInt64(v)
	if !ok {
		return nil, authError(name + " must be an integer")
	}
	return &n, nil
}

func numberToInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		return 0, false
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n > math.MaxInt64 || n < math.MinInt64 {
			return 0, false
		}
		return int64(n), true
	case float32:
		return numberToInt64(float64(n))
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint:
		if uint64(n) > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	default:
		return 0, false
	}
}

func authExcludedModels(fields map[string]any) ([]string, error) {
	v, exists := fields["excluded_models"]
	if !exists || v == nil {
		return nil, nil
	}
	var raw []string
	switch x := v.(type) {
	case string:
		for _, part := range strings.Split(x, ",") {
			raw = append(raw, part)
		}
	case []any:
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, authError("excluded_models must contain only strings")
			}
			raw = append(raw, s)
		}
	case []string:
		raw = append(raw, x...)
	default:
		return nil, authError("excluded_models must be a string array")
	}
	out, err := normalizeGlobs(raw, "excluded_models")
	if err != nil {
		return nil, authError("invalid glob pattern in excluded_models")
	}
	return out, nil
}

func authThinking(fields map[string]any, base thinkingDefaults) (thinkingDefaults, error) {
	override, err := authThinkingRaw(fields)
	if err != nil {
		return thinkingDefaults{}, err
	}
	if override.ReasoningEffort != "" && override.ThinkingBudget != nil {
		return thinkingDefaults{}, authError("reasoning_effort and thinking_budget cannot both be set")
	}
	return base.merge(override), nil
}

func authThinkingRaw(fields map[string]any) (thinkingDefaults, error) {
	var out thinkingDefaults
	enable, err := authBool(fields, "enable_thinking")
	if err != nil {
		return out, err
	}
	out.EnableThinking = enable
	effort, ok, err := authString(fields, "reasoning_effort")
	if err != nil {
		return out, err
	}
	if ok && effort != "" {
		normalized, valid := normalizeEffortName(effort)
		if !valid {
			return out, authError("reasoning_effort must be none, minimal, low, medium, high, xhigh or max")
		}
		out.ReasoningEffort = normalized
	}
	budget, err := authInt(fields, "thinking_budget")
	if err != nil {
		return out, err
	}
	if budget != nil {
		if *budget <= 0 || *budget > math.MaxInt32 {
			return out, authError("thinking_budget must be a positive integer")
		}
		v := int(*budget)
		out.ThinkingBudget = &v
	}
	preserve, err := authBool(fields, "preserve_thinking")
	if err != nil {
		return out, err
	}
	out.PreserveThinking = preserve
	return out, nil
}

func authQuotaLimits(fields map[string]any) (map[string]LimitSpec, error) {
	v, exists := fields["quota_limits"]
	if !exists || v == nil {
		return nil, nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, authError("quota_limits must be an object keyed by window")
	}
	out := make(map[string]LimitSpec, len(obj))
	for rawWindow, rawSpec := range obj {
		window, valid := canonicalWindow(rawWindow)
		if !valid {
			return nil, authError("quota_limits contains an unknown window")
		}
		specMap, ok := rawSpec.(map[string]any)
		if !ok {
			return nil, authError("quota_limits window values must be objects")
		}
		var spec LimitSpec
		if raw, exists := specMap["requests"]; exists && raw != nil {
			n, ok := numberToInt64(raw)
			if !ok || n < 0 {
				return nil, authError("quota_limits requests must be nonnegative integers")
			}
			spec.Requests = n
		}
		if raw, exists := specMap["tokens"]; exists && raw != nil {
			n, ok := numberToInt64(raw)
			if !ok || n < 0 {
				return nil, authError("quota_limits tokens must be nonnegative integers")
			}
			spec.Tokens = n
		}
		out[window] = spec
	}
	return out, nil
}

func mergeLimits(base map[string]LimitSpec, override map[string]LimitSpec) map[string]LimitSpec {
	out := make(map[string]LimitSpec, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}
