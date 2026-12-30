package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"strings"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const (
	providerID                 = "qwen"
	legacyProviderID           = "qwencloud"
	modelNamespace             = "qwencloud"
	defaultRegion              = "ap-southeast-1"
	defaultPaygBaseURL         = ""
	defaultTokenPlanBaseURL    = "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1"
	defaultTokenPlanCatalogURL = "https://ap-southeast-1-cs-data.qwencloud.com/cli/api.json?action=IntlBroadScopeAspnGateway&product=sfm_bailian&api=zeldaHttp.dashscopeModel./zelda/api/v1/modelCenter/listTokenPlanModels"
	defaultRefreshTTL          = 10 * time.Minute
	defaultFetchTimeout        = 15 * time.Second
	defaultQuotaCacheTTL       = 60 * time.Second
)

var (
	regionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,31}$`)
	apiKeyBadChar = regexp.MustCompile(`[\x00-\x20\x7f]`)
)

type rawDuration struct {
	value time.Duration
	set   bool
}

func (d *rawDuration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return fmt.Errorf("duration must be a string such as 10m or 15s")
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return fmt.Errorf("duration must not be empty")
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q", s)
	}
	d.value = v
	d.set = true
	return nil
}

type LimitSpec struct {
	Requests int64 `yaml:"requests" json:"requests"`
	Tokens   int64 `yaml:"tokens" json:"tokens"`
}

type rawModelOverride struct {
	DisplayName         string `yaml:"display_name"`
	ContextLength       int64  `yaml:"context_length"`
	MaxCompletionTokens int64  `yaml:"max_completion_tokens"`
}

type rawQuotaConfig struct {
	Enabled  *bool                `yaml:"enabled"`
	CacheTTL rawDuration          `yaml:"cache_ttl"`
	Limits   map[string]LimitSpec `yaml:"limits"`
}

type rawThinkingConfig struct {
	EnableThinking   *bool  `yaml:"enable_thinking"`
	ReasoningEffort  string `yaml:"reasoning_effort"`
	ThinkingBudget   *int   `yaml:"thinking_budget"`
	PreserveThinking *bool  `yaml:"preserve_thinking"`
}

type rawConfig struct {
	Enabled *bool `yaml:"enabled"`
	// Priority and store are host-owned plugin metadata and are accepted
	// (but not interpreted) here because the host injects them into the plugin
	// config. plugin-store installations persist a "store" mapping.
	Priority            int                         `yaml:"priority"`
	Store               any                         `yaml:"store"`
	Region              string                      `yaml:"region"`
	PaygBaseURL         string                      `yaml:"payg_base_url"`
	TokenPlanBaseURL    string                      `yaml:"token_plan_base_url"`
	TokenPlanCatalogURL string                      `yaml:"token_plan_catalog_url"`
	PaygModelsURL       string                      `yaml:"payg_models_url"`
	PublicBaseURL       string                      `yaml:"public_base_url"`
	RefreshTTL          rawDuration                 `yaml:"refresh_ttl"`
	FetchTimeout        rawDuration                 `yaml:"fetch_timeout"`
	StaticFallback      *bool                       `yaml:"static_fallback"`
	ExcludedModels      []string                    `yaml:"excluded_models"`
	ModelOverrides      map[string]rawModelOverride `yaml:"model_overrides"`
	Quota               rawQuotaConfig              `yaml:"quota"`
	Thinking            rawThinkingConfig           `yaml:"thinking"`
}

type thinkingDefaults struct {
	EnableThinking   *bool
	ReasoningEffort  string
	ThinkingBudget   *int
	PreserveThinking *bool
}

func (t thinkingDefaults) empty() bool {
	return t.EnableThinking == nil && t.ReasoningEffort == "" && t.ThinkingBudget == nil && t.PreserveThinking == nil
}

func (t thinkingDefaults) merge(override thinkingDefaults) thinkingDefaults {
	out := t
	if override.EnableThinking != nil {
		v := *override.EnableThinking
		out.EnableThinking = &v
	}
	if override.ReasoningEffort != "" {
		out.ReasoningEffort = override.ReasoningEffort
		out.ThinkingBudget = nil
	}
	if override.ThinkingBudget != nil {
		v := *override.ThinkingBudget
		out.ThinkingBudget = &v
		out.ReasoningEffort = ""
	}
	if override.PreserveThinking != nil {
		v := *override.PreserveThinking
		out.PreserveThinking = &v
	}
	return out
}

type config struct {
	Enabled             bool
	Region              string
	PaygBaseURL         string
	TokenPlanBaseURL    string
	TokenPlanCatalogURL string
	PaygModelsURL       string
	PublicBaseURL       string
	RefreshTTL          time.Duration
	FetchTimeout        time.Duration
	StaticFallback      bool
	ExcludedModels      []string
	Overrides           map[string]providerkit.ModelOverride
	QuotaEnabled        bool
	QuotaCacheTTL       time.Duration
	QuotaLimits         map[string]LimitSpec
	Thinking            thinkingDefaults
}

func configError(message string) error {
	return &pluginabi.Error{Code: "invalid_config", Message: message, HTTPStatus: 400}
}

func parseConfig(raw []byte) (*config, error) {
	var rc rawConfig
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&rc); err != nil && !errors.Is(err, io.EOF) {
			return nil, configError("invalid plugin configuration")
		}
	}

	cfg := &config{
		Enabled:             true,
		Region:              defaultRegion,
		PaygBaseURL:         defaultPaygBaseURL,
		TokenPlanBaseURL:    defaultTokenPlanBaseURL,
		TokenPlanCatalogURL: defaultTokenPlanCatalogURL,
		RefreshTTL:          defaultRefreshTTL,
		FetchTimeout:        defaultFetchTimeout,
		StaticFallback:      true,
		QuotaEnabled:        true,
		QuotaCacheTTL:       defaultQuotaCacheTTL,
		QuotaLimits:         map[string]LimitSpec{},
	}
	if rc.Enabled != nil {
		cfg.Enabled = *rc.Enabled
	}
	if strings.TrimSpace(rc.Region) != "" {
		cfg.Region = strings.ToLower(strings.TrimSpace(rc.Region))
	}
	if !regionPattern.MatchString(cfg.Region) {
		return nil, configError("invalid region")
	}
	if strings.TrimSpace(rc.PaygBaseURL) != "" {
		cfg.PaygBaseURL = strings.TrimSpace(rc.PaygBaseURL)
	}
	if strings.TrimSpace(rc.TokenPlanBaseURL) != "" {
		cfg.TokenPlanBaseURL = strings.TrimSpace(rc.TokenPlanBaseURL)
	}
	if strings.TrimSpace(rc.TokenPlanCatalogURL) != "" {
		cfg.TokenPlanCatalogURL = strings.TrimSpace(rc.TokenPlanCatalogURL)
	}
	if strings.TrimSpace(rc.PaygModelsURL) != "" {
		cfg.PaygModelsURL = strings.TrimSpace(rc.PaygModelsURL)
	}
	if strings.TrimSpace(rc.PublicBaseURL) != "" {
		cfg.PublicBaseURL = strings.TrimRight(strings.TrimSpace(rc.PublicBaseURL), "/")
	}
	if rc.RefreshTTL.set {
		if rc.RefreshTTL.value <= 0 {
			return nil, configError("refresh_ttl must be positive")
		}
		cfg.RefreshTTL = rc.RefreshTTL.value
	}
	if rc.FetchTimeout.set {
		if rc.FetchTimeout.value <= 0 {
			return nil, configError("fetch_timeout must be positive")
		}
		cfg.FetchTimeout = rc.FetchTimeout.value
	}
	if rc.StaticFallback != nil {
		cfg.StaticFallback = *rc.StaticFallback
	}

	replaceRegion := func(s string) string { return strings.ReplaceAll(s, "{region}", cfg.Region) }
	if cfg.PaygBaseURL != "" {
		if err := validateEndpointURL(replaceRegion(cfg.PaygBaseURL), false, false); err != nil {
			return nil, configError("invalid payg_base_url")
		}
	}
	if err := validateEndpointURL(replaceRegion(cfg.TokenPlanBaseURL), false, false); err != nil {
		return nil, configError("invalid token_plan_base_url")
	}
	if err := validateEndpointURL(cfg.TokenPlanCatalogURL, true, true); err != nil {
		return nil, configError("invalid token_plan_catalog_url")
	}
	if cfg.PaygModelsURL != "" {
		if err := validateEndpointURL(replaceRegion(cfg.PaygModelsURL), true, false); err != nil {
			return nil, configError("invalid payg_models_url")
		}
	}
	if cfg.PublicBaseURL != "" {
		if err := validatePublicBaseURL(cfg.PublicBaseURL); err != nil {
			return nil, configError("invalid public_base_url")
		}
	}

	var err error
	cfg.ExcludedModels, err = normalizeGlobs(rc.ExcludedModels, "excluded_models")
	if err != nil {
		return nil, configError(err.Error())
	}
	cfg.Overrides = map[string]providerkit.ModelOverride{}
	for rawID, ov := range rc.ModelOverrides {
		id := strings.TrimSpace(rawID)
		id = strings.TrimPrefix(id, modelNamespace+"/")
		if id == "" {
			return nil, configError("model_overrides keys must be nonempty model ids")
		}
		if ov.ContextLength < 0 || ov.MaxCompletionTokens < 0 {
			return nil, configError("model_overrides token limits must be nonnegative")
		}
		cfg.Overrides[id] = providerkit.ModelOverride{
			DisplayName:         strings.TrimSpace(ov.DisplayName),
			ContextLength:       ov.ContextLength,
			MaxCompletionTokens: ov.MaxCompletionTokens,
		}
	}

	if rc.Quota.Enabled != nil {
		cfg.QuotaEnabled = *rc.Quota.Enabled
	}
	if rc.Quota.CacheTTL.set {
		if rc.Quota.CacheTTL.value <= 0 {
			return nil, configError("quota.cache_ttl must be positive")
		}
		cfg.QuotaCacheTTL = rc.Quota.CacheTTL.value
	}
	for rawWindow, spec := range rc.Quota.Limits {
		window, ok := canonicalWindow(rawWindow)
		if !ok {
			return nil, configError("unknown quota limit window; use 5h, daily, weekly or monthly")
		}
		if spec.Requests < 0 || spec.Tokens < 0 {
			return nil, configError("quota limits must be nonnegative")
		}
		cfg.QuotaLimits[window] = spec
	}

	cfg.Thinking, err = parseThinkingDefaults(rc.Thinking)
	if err != nil {
		return nil, configError(err.Error())
	}
	return cfg, nil
}

func parseThinkingDefaults(raw rawThinkingConfig) (thinkingDefaults, error) {
	var out thinkingDefaults
	if raw.EnableThinking != nil {
		v := *raw.EnableThinking
		out.EnableThinking = &v
	}
	if raw.ReasoningEffort != "" {
		effort, ok := normalizeEffortName(raw.ReasoningEffort)
		if !ok {
			return thinkingDefaults{}, fmt.Errorf("thinking.reasoning_effort must be none, minimal, low, medium, high, xhigh or max")
		}
		out.ReasoningEffort = effort
	}
	if raw.ThinkingBudget != nil {
		if *raw.ThinkingBudget <= 0 {
			return thinkingDefaults{}, fmt.Errorf("thinking.thinking_budget must be positive")
		}
		v := *raw.ThinkingBudget
		out.ThinkingBudget = &v
	}
	if out.ReasoningEffort != "" && out.ThinkingBudget != nil {
		return thinkingDefaults{}, fmt.Errorf("thinking.reasoning_effort and thinking.thinking_budget cannot both be set")
	}
	if raw.PreserveThinking != nil {
		v := *raw.PreserveThinking
		out.PreserveThinking = &v
	}
	return out, nil
}

func normalizeEffortName(raw string) (string, bool) {
	e := strings.ToLower(strings.TrimSpace(raw))
	switch e {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return e, true
	default:
		return "", false
	}
}

func canonicalWindow(raw string) (string, bool) {
	w := strings.ToLower(strings.TrimSpace(raw))
	w = strings.ReplaceAll(w, "_", "-")
	switch w {
	case "5h", "five-hour", "fivehour", "5-hour":
		return "5h", true
	case "daily", "day":
		return "daily", true
	case "weekly", "week":
		return "weekly", true
	case "monthly", "month":
		return "monthly", true
	default:
		return "", false
	}
}

func normalizeGlobs(in []string, field string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = strings.TrimPrefix(p, modelNamespace+"/")
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("invalid glob pattern in %s", field)
		}
		out = append(out, p)
	}
	return out, nil
}

func validatePublicBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("URL must use HTTP or HTTPS")
	}
	return nil
}

func validateEndpointURL(raw string, allowQuery, allowFragment bool) error {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Host == "" {
		return fmt.Errorf("invalid URL")
	}
	if u.User != nil {
		return fmt.Errorf("URL credentials are not allowed")
	}
	if !allowQuery && u.RawQuery != "" {
		return fmt.Errorf("query is not allowed")
	}
	if !allowFragment && u.Fragment != "" {
		return fmt.Errorf("fragment is not allowed")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("URL must use HTTPS (HTTP is allowed only for loopback)")
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c *config) regionTemplate(raw, region string) string {
	return strings.ReplaceAll(raw, "{region}", region)
}

func configsEquivalent(previous, proposed []byte) bool {
	a, errA := parseConfig(previous)
	b, errB := parseConfig(proposed)
	if errA != nil || errB != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}

func defaultThinkingSupport(levels []string, zeroAllowed bool) *pluginapi.ThinkingSupport {
	if len(levels) == 0 {
		levels = []string{"low", "medium", "high"}
	}
	return &pluginapi.ThinkingSupport{
		Min:            1,
		Max:            131072,
		ZeroAllowed:    zeroAllowed,
		DynamicAllowed: true,
		Levels:         append([]string(nil), levels...),
	}
}
