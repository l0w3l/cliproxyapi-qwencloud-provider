package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// staticTokenPlanIDs is the fallback catalog for Token Plan, taken from the
// official catalog snapshot plus the documented Team-only extras.
var staticTokenPlanIDs = []string{
	"auto",
	"qwen4-max",
	"qwen4-35b-a3b",
	"qwen3.8-max",
	"qwen3.8-flash",
	"qwen3.7-plus",
	"qwen3.7-max",
	"qwen3.6-flash",
	"qwen3.6-plus",
	"deepseek-v4.1-flash-1214",
	"deepseek-v4.1-flash-1017",
	"deepseek-v4.1-flash",
	"deepseek-v4-pro-0813",
	"deepseek-v4-pro",
	"deepseek-v4-flash-0731",
	"deepseek-v4-flash",
	"deepseek-v3.2",
	"glm-5.4",
	"glm-5.3",
	"glm-5.2",
	"glm-5.1",
	"kimi-k2.7-code",
	"decision-model",
	"wan2.7-image",
	"wan2.7-image-pro",
	"qwen-image-3.0-pro",
	"wan3.0-video",
	"qwen-audio-3.0-tts-plus",
	"qwen-audio-3.0-asr-flash",
	"qwen-audio-3.0-realtime-plus",
	"happywan",
}

var tokenPlanTeamOnly = map[string]bool{
	"qwen3.6-plus":      true,
	"deepseek-v4-flash": true,
	"deepseek-v3.2":     true,
	"kimi-k2.7-code":    true,
	"glm-5.1":           true,
}

// staticPaygIDs is a broad chat-completions PAYG fallback catalog. Model
// discovery is attempted when payg_models_url is configured; this list keeps
// the provider useful when the account/region has no API-key model endpoint.
var staticPaygIDs = []string{
	"auto",
	"decision-model",
	"qwen4-max",
	"qwen4-35b-a3b",
	"qwen3.8-max",
	"qwen3.8-max-0902",
	"qwen3.8-flash",
	"qwen3.8-27b",
	"qwen3.8-2.4t-a95b",
	"qwen3.8-omni-flash",
	"qwen3.7-max",
	"qwen3.7-max-2026-05-17",
	"qwen3.7-max-2026-05-20",
	"qwen3.7-max-2026-06-08",
	"qwen3.7-max-preview",
	"qwen3.7-plus",
	"qwen3.7-plus-2026-05-26",
	"qwen3.7-flash",
	"qwen3.7-flash-2026-07-15",
	"qwen3.6-plus",
	"qwen3.6-plus-2026-04-02",
	"qwen3.6-flash",
	"qwen3.6-flash-2026-04-16",
	"qwen3.6-35b-a3b",
	"qwen3.5-plus",
	"qwen3.5-plus-2026-02-15",
	"qwen3.5-plus-2026-04-20",
	"qwen3.5-flash",
	"qwen3.5-flash-2026-02-23",
	"qwen3.5-omni-flash",
	"qwen3.5-omni-plus",
	"qwen3-max",
	"qwen3-max-2026-01-23",
	"qwen-plus",
	"qwen-plus-latest",
	"qwen-plus-2025-04-28",
	"qwen-flash",
	"qwen-flash-2025-07-28",
	"qwen-turbo",
	"qwen-max",
	"qwen-long",
	"qwen3-coder-next",
	"qwen3-coder-plus",
	"qwen3-coder-flash",
	"qwen3-vl-plus",
	"qwen3-vl-flash",
	"qwen3-vl-235b-a22b-thinking",
	"qwen3-vl-235b-a22b-instruct",
	"qwen-vl-max",
	"qwen-vl-plus",
	"qwen-vl-ocr",
	"qwen-vl-ocr-2025-11-20",
	"qwen3-omni-flash",
	"qwen-plus-character",
	"qwen-plus-character-ja",
	"qwen-flash-character",
	"qwen-mt-plus",
	"qwen-mt-flash",
	"qwen-mt-lite",
	"qwen-mt-turbo",
	"deepseek-v4.1-flash-1214",
	"deepseek-v4.1-flash-1017",
	"deepseek-v4.1-flash",
	"deepseek-v4-pro-0813",
	"deepseek-v4-pro",
	"deepseek-v4-flash-0731",
	"deepseek-v4-flash",
	"deepseek-v3.2",
	"deepseek-r1",
	"kimi-k3",
	"kimi-k3.1-pro",
	"kimi-k2.7-code",
	"kimi-k2.6",
	"kimi-k2.5",
	"glm-5.4",
	"glm-5.3",
	"glm-5.2",
	"glm-5.2-fast-preview",
	"glm-5.1",
	"glm-5",
	"MiniMax-M2.5",
}

var displayNames = map[string]string{
	"auto":                "Auto",
	"decision-model":      "Decision Model",
	"qwen4-max":           "Qwen4-Max",
	"qwen3.8-max":         "Qwen3.8-Max",
	"qwen3.8-flash":       "Qwen3.8-Flash",
	"qwen3.7-max":         "Qwen3.7-Max",
	"qwen3.7-plus":        "Qwen3.7-Plus",
	"qwen3.6-plus":        "Qwen3.6-Plus",
	"qwen3.6-flash":       "Qwen3.6-Flash",
	"deepseek-v4-pro":     "DeepSeek-V4 Pro",
	"deepseek-v4.1-flash": "DeepSeek-V4.1 Flash",
	"glm-5.4":             "GLM-5.4",
	"glm-5.3":             "GLM-5.3",
	"glm-5.2":             "GLM-5.2",
	"kimi-k2.7-code":      "Kimi-K2.7 Code",
	"MiniMax-M2.5":        "MiniMax-M2.5",
}

func thinkingOnlyModel(id string) bool {
	switch strings.ToLower(id) {
	case "glm-5.4", "glm-5.3", "kimi-k2.7-code", "qwen3.8-2.4t-a95b", "qwen3.7-max-preview", "qwen3.7-max-2026-05-17", "minimax-m2.5", "deepseek-r1":
		return true
	}
	return strings.HasSuffix(strings.ToLower(id), "-thinking")
}

func supportsThinkingModel(id string) bool {
	l := strings.ToLower(id)
	if thinkingOnlyModel(l) {
		return true
	}
	if strings.Contains(l, "character") {
		return false
	}
	for _, p := range []string{"qwen3.8", "qwen4", "qwen3.7", "qwen3.6", "qwen3.5", "qwen3-vl", "qwen3-omni", "deepseek-v4", "glm-5", "kimi-k3", "kimi-k2.7", "minimax-m2"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return l == "auto" || l == "qwen3-max" || strings.HasPrefix(l, "qwen3-max-") || l == "qwen-plus" || strings.HasPrefix(l, "qwen-plus-20") || l == "qwen-plus-latest" || l == "qwen-flash" || strings.HasPrefix(l, "qwen-flash-20") || strings.HasPrefix(l, "qwen3-vl-")
}

func levelsForModel(id string) []string {
	l := strings.ToLower(strings.TrimSpace(id))
	switch l {
	case "auto", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-flash", "qwen3.6-plus",
		"glm-5.3", "glm-5.2", "glm-5.1", "glm-5",
		"kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5", "minimax-m2.5":
		return []string{"low", "medium", "high", "xhigh"}
	case "qwen3.7-max-preview", "qwen3.7-max-2026-05-17", "qwen3.7-max-2026-05-20", "qwen3.7-max-2026-06-08",
		"qwen3.7-plus-2026-05-26", "qwen3.6-flash-2026-04-16", "qwen3.6-plus-2026-04-02",
		"qwen3.7-flash", "qwen3.7-flash-2026-07-15":
		return []string{"low", "medium", "high", "xhigh"}
	case "qwen4-max", "qwen4-35b-a3b":
		return []string{"low", "high", "xhigh"}
	case "qwen3.8-max", "qwen3.8-max-0902", "qwen3.8-flash":
		return []string{"low", "medium", "xhigh"}
	case "glm-5.4":
		return []string{"low", "high", "max"}
	case "deepseek-v4.1-flash":
		return []string{"low", "high", "max"}
	case "deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1214", "deepseek-v4-pro":
		return []string{"high", "max"}
	case "deepseek-v4-pro-0813", "deepseek-v4-flash-0731":
		return []string{"low", "high", "max"}
	}
	switch {
	case strings.HasPrefix(l, "qwen4-"):
		return []string{"low", "high", "xhigh"}
	case strings.HasPrefix(l, "qwen3.8-max"), strings.HasPrefix(l, "qwen3.8-flash"):
		return []string{"low", "medium", "xhigh"}
	case strings.HasPrefix(l, "qwen3.7-"), strings.HasPrefix(l, "qwen3.6-"):
		return []string{"low", "medium", "high", "xhigh"}
	case strings.HasPrefix(l, "glm-5"):
		return []string{"low", "medium", "high", "xhigh"}
	case strings.HasPrefix(l, "kimi-k2"), l == "minimax-m2.5":
		return []string{"low", "medium", "high", "xhigh"}
	case l == "deepseek-v4.1-flash-1017", l == "deepseek-v4.1-flash-1214", l == "deepseek-v4-pro":
		return []string{"high", "max"}
	case strings.HasPrefix(l, "deepseek-v4"), strings.HasPrefix(l, "deepseek-v3"):
		return []string{"low", "high", "max"}
	default:
		return []string{"low", "medium", "high"}
	}
}

func thinkingForModel(id string) *pluginapi.ThinkingSupport {
	if !supportsThinkingModel(id) {
		return nil
	}
	levels := levelsForModel(id)
	return defaultThinkingSupport(levels, !thinkingOnlyModel(id))
}

func ownerForModel(id string) string {
	l := strings.ToLower(id)
	switch {
	case strings.HasPrefix(l, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(l, "glm"):
		return "zhipu-ai"
	case strings.HasPrefix(l, "kimi"):
		return "moonshot"
	case strings.HasPrefix(l, "minimax"):
		return "minimax"
	case l == "decision-model":
		return "qwen-domain-model"
	default:
		return "qwen"
	}
}

func displayNameForModel(id string) string {
	if name, ok := displayNames[id]; ok {
		return name
	}
	if strings.EqualFold(id, "minimax-m2.5") {
		return "MiniMax-M2.5"
	}
	return id
}

func modalitiesForModel(id string) ([]string, []string) {
	l := strings.ToLower(id)
	in := []string{"text"}
	vision := strings.Contains(l, "vl") || strings.HasPrefix(l, "qwen3.8") || strings.HasPrefix(l, "qwen4") ||
		strings.HasPrefix(l, "qwen3.7-plus") || strings.HasPrefix(l, "qwen3.6") || strings.HasPrefix(l, "qwen3.5") ||
		strings.HasPrefix(l, "qwen3-omni") || strings.HasPrefix(l, "deepseek-v4.1") || strings.HasPrefix(l, "glm-5.4") ||
		l == "decision-model"
	if vision {
		in = append(in, "image")
	}
	if strings.HasPrefix(l, "qwen3.8-max") || strings.HasPrefix(l, "qwen3.8-flash") ||
		strings.HasPrefix(l, "qwen3.5-plus") || strings.HasPrefix(l, "qwen3.5-flash") ||
		strings.HasPrefix(l, "qwen3.5-omni") || strings.HasPrefix(l, "qwen3.8-omni") {
		in = append(in, "video")
	}
	out := []string{"text"}
	if strings.Contains(l, "omni") {
		in = append(in, "audio")
		out = []string{"text", "audio"}
	}
	return in, out
}

func modelLimitsForID(id string) (contextLength, maxCompletion int64) {
	switch strings.ToLower(id) {
	case "qwen4-max":
		return 1000000, 262144
	case "qwen4-35b-a3b":
		return 983616, 0
	case "auto":
		return 1000000, 393216
	case "qwen3.8-max", "qwen3.8-max-0902", "qwen3.8-flash":
		return 983616, 131072
	case "qwen3.7-max", "qwen3.7-max-2026-05-17", "qwen3.7-max-2026-05-20", "qwen3.7-max-2026-06-08", "qwen3.7-max-preview", "qwen3.7-plus", "qwen3.7-plus-2026-05-26", "qwen3.6-plus", "qwen3.6-plus-2026-04-02", "qwen3.6-flash", "qwen3.6-flash-2026-04-16":
		return 1000000, 65536
	case "deepseek-v4.1-flash", "deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1214", "deepseek-v4-pro", "deepseek-v4-pro-0813", "deepseek-v4-flash-0731":
		return 1000000, 65536
	case "glm-5.4":
		return 1048576, 131072
	case "glm-5.3", "glm-5.2":
		return 1000000, 16384
	case "glm-5.1", "glm-5":
		return 202752, 16384
	case "kimi-k2.7-code", "kimi-k2.6", "kimi-k2.5":
		return 262144, 0
	case "minimax-m2.5":
		return 204800, 0
	case "qwen-vl-ocr", "qwen-vl-ocr-2025-11-20":
		return 38192, 8192
	default:
		return 0, 0
	}
}

func staticModelInfo(id string) pluginapi.ModelInfo {
	ctxLen, maxComp := modelLimitsForID(id)
	inMod, outMod := modalitiesForModel(id)
	return pluginapi.ModelInfo{
		ID:                         id,
		Object:                     "model",
		OwnedBy:                    ownerForModel(id),
		Type:                       "chat",
		Name:                       id,
		DisplayName:                displayNameForModel(id),
		Description:                "QwenCloud chat model",
		ContextLength:              ctxLen,
		MaxCompletionTokens:        maxComp,
		SupportedGenerationMethods: []string{"chat.completions"},
		SupportedParameters:        []string{"tools", "tool_choice", "temperature", "top_p", "max_tokens", "stream"},
		SupportedInputModalities:   inMod,
		SupportedOutputModalities:  outMod,
		Thinking:                   thinkingForModel(id),
	}
}

func staticModels(ids []string) []pluginapi.ModelInfo {
	out := make([]pluginapi.ModelInfo, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, staticModelInfo(id))
	}
	return out
}

type modelCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]modelCacheEntry
	flights map[string]*modelCacheFlight
	now     func() time.Time
}

type modelCacheEntry struct {
	expires time.Time
	models  []pluginapi.ModelInfo
}

type modelCacheFlight struct {
	ready  chan struct{}
	models []pluginapi.ModelInfo
	err    error
}

func newModelCache(ttl time.Duration) *modelCache {
	if ttl <= 0 {
		ttl = defaultRefreshTTL
	}
	return &modelCache{ttl: ttl, entries: map[string]modelCacheEntry{}, flights: map[string]*modelCacheFlight{}, now: time.Now}
}

func cloneModels(in []pluginapi.ModelInfo) []pluginapi.ModelInfo {
	if in == nil {
		return nil
	}
	out := make([]pluginapi.ModelInfo, len(in))
	for i := range in {
		out[i] = in[i]
		out[i] = cloneModelValue(out[i])
	}
	return out
}

func cloneModelValue(m pluginapi.ModelInfo) pluginapi.ModelInfo {
	if m.Thinking != nil {
		t := *m.Thinking
		t.Levels = append([]string(nil), m.Thinking.Levels...)
		m.Thinking = &t
	}
	m.SupportedGenerationMethods = append([]string(nil), m.SupportedGenerationMethods...)
	m.SupportedParameters = append([]string(nil), m.SupportedParameters...)
	m.SupportedInputModalities = append([]string(nil), m.SupportedInputModalities...)
	m.SupportedOutputModalities = append([]string(nil), m.SupportedOutputModalities...)
	return m
}

func (c *modelCache) get(ctx context.Context, key string, fetch func() ([]pluginapi.ModelInfo, error)) ([]pluginapi.ModelInfo, error) {
	for {
		c.mu.Lock()
		now := c.now()
		if e, ok := c.entries[key]; ok && now.Before(e.expires) {
			models := cloneModels(e.models)
			c.mu.Unlock()
			return models, nil
		}
		if f, ok := c.flights[key]; ok {
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-f.ready:
			}
			if f.err != nil {
				return nil, f.err
			}
			return cloneModels(f.models), nil
		}
		f := &modelCacheFlight{ready: make(chan struct{})}
		c.flights[key] = f
		c.mu.Unlock()

		models, err := fetch()
		c.mu.Lock()
		f.models = cloneModels(models)
		f.err = err
		if err == nil {
			c.entries[key] = modelCacheEntry{expires: c.now().Add(c.ttl), models: cloneModels(models)}
		}
		delete(c.flights, key)
		close(f.ready)
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return models, nil
	}
}

type modelsProvider struct {
	cfg  *config
	tp   *providerkit.ModelCatalog
	payg *providerkit.ModelCatalog
}

func newModelsProvider(cfg *config) *modelsProvider {
	tpStatic := staticModels(staticTokenPlanIDs)
	paygStatic := staticModels(staticPaygIDs)
	if !cfg.StaticFallback {
		tpStatic = nil
		paygStatic = nil
	}
	tpCache := newModelCache(cfg.RefreshTTL)
	paygCache := newModelCache(cfg.RefreshTTL)

	tpFetch := func(ctx context.Context, req pluginapi.AuthModelRequest) ([]pluginapi.ModelInfo, error) {
		auth, err := parseAuthConfig(cfg, req.StorageJSON, req.Metadata)
		if err != nil {
			return nil, err
		}
		modelsURL := modelsURLFromBase(auth.BaseURL)
		digest := sha256.Sum256([]byte(auth.APIKey))
		key := "tp\x00" + auth.Edition + "\x00" + auth.Region + "\x00" + cfg.TokenPlanCatalogURL + "\x00" + modelsURL + "\x00" + hex.EncodeToString(digest[:])
		return tpCache.get(ctx, key, func() ([]pluginapi.ModelInfo, error) {
			fctx, cancel := context.WithTimeout(ctx, cfg.FetchTimeout)
			defer cancel()
			live, liveErr := fetchOpenAIModels(fctx, req.HTTPClient, modelsURL, auth.APIKey)
			if liveErr == nil {
				catalog, catErr := fetchTokenPlanModels(fctx, req.HTTPClient, cfg.TokenPlanCatalogURL, auth.Region, auth.Edition)
				if catErr == nil {
					live = mergeTokenPlanMetadata(live, catalog)
				}
				return live, nil
			}
			catalog, catErr := fetchTokenPlanModels(fctx, req.HTTPClient, cfg.TokenPlanCatalogURL, auth.Region, auth.Edition)
			if catErr == nil {
				return catalog, nil
			}
			return nil, liveErr
		})
	}
	paygFetch := func(ctx context.Context, req pluginapi.AuthModelRequest) ([]pluginapi.ModelInfo, error) {
		auth, err := parseAuthConfig(cfg, req.StorageJSON, req.Metadata)
		if err != nil {
			return nil, err
		}
		modelsURL := modelsURLFromBase(auth.BaseURL)
		if cfg.PaygModelsURL != "" {
			modelsURL = cfg.regionTemplate(cfg.PaygModelsURL, auth.Region)
		}
		digest := sha256.Sum256([]byte(auth.APIKey))
		key := "payg\x00" + auth.Region + "\x00" + modelsURL + "\x00" + hex.EncodeToString(digest[:])
		return paygCache.get(ctx, key, func() ([]pluginapi.ModelInfo, error) {
			fctx, cancel := context.WithTimeout(ctx, cfg.FetchTimeout)
			defer cancel()
			return fetchOpenAIModels(fctx, req.HTTPClient, modelsURL, auth.APIKey)
		})
	}

	overrides := cfg.Overrides
	if overrides == nil {
		overrides = map[string]providerkit.ModelOverride{}
	}
	tp := providerkit.NewModelCatalog(providerkit.ModelCatalogConfig{
		Namespace:               modelNamespace,
		Static:                  tpStatic,
		Fetch:                   tpFetch,
		TTL:                     cfg.RefreshTTL,
		Overrides:               overrides,
		Deny:                    cfg.ExcludedModels,
		KeepContributorSiblings: true,
	})
	payg := providerkit.NewModelCatalog(providerkit.ModelCatalogConfig{
		Namespace:               modelNamespace,
		Static:                  paygStatic,
		Fetch:                   paygFetch,
		TTL:                     cfg.RefreshTTL,
		Overrides:               overrides,
		Deny:                    cfg.ExcludedModels,
		KeepContributorSiblings: true,
	})
	return &modelsProvider{cfg: cfg, tp: tp, payg: payg}
}

func modelsURLFromBase(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	if strings.HasSuffix(base, "/models") {
		return base
	}
	return base + "/models"
}

func mergeTokenPlanMetadata(live, catalog []pluginapi.ModelInfo) []pluginapi.ModelInfo {
	byID := make(map[string]pluginapi.ModelInfo, len(catalog))
	for _, m := range catalog {
		byID[m.ID] = m
	}
	out := make([]pluginapi.ModelInfo, len(live))
	for i, m := range live {
		if cat, ok := byID[m.ID]; ok {
			if cat.DisplayName != "" {
				m.DisplayName = cat.DisplayName
			}
			if cat.Description != "" {
				m.Description = cat.Description
			}
			if cat.OwnedBy != "" {
				m.OwnedBy = cat.OwnedBy
			}
			if cat.ContextLength > 0 {
				m.ContextLength = cat.ContextLength
			}
			if cat.MaxCompletionTokens > 0 {
				m.MaxCompletionTokens = cat.MaxCompletionTokens
			}
			if cat.Thinking != nil {
				m.Thinking = cat.Thinking
			}
			if len(cat.SupportedInputModalities) > 0 {
				m.SupportedInputModalities = cat.SupportedInputModalities
			}
		}
		out[i] = m
	}
	return out
}

func consoleSiteForRegion(region string) string {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "ap-southeast-1":
		return "QWENCLOUD"
	case "cn-beijing":
		return "CN_BEIJING_QWENCLOUD"
	case "us-east-1":
		return "US_EAST_1_QWENCLOUD"
	case "eu-central-1":
		return "EU_CENTRAL_1_QWENCLOUD"
	case "cn-hongkong":
		return "CN_HONGKONG_QWENCLOUD"
	case "ap-northeast-1":
		return "AP_NORTHEAST_1_QWENCLOUD"
	default:
		return "QWENCLOUD"
	}
}

func modelsFetchError(message string) error {
	return &pluginabi.Error{Code: "models_fetch_failed", Message: message, HTTPStatus: 502}
}

func (p *modelsProvider) providerName(string) string {
	return providerID
}

func (p *modelsProvider) RegisterModels(ctx context.Context, req pluginapi.ModelRegistrationRequest) (pluginapi.ModelRegistrationResponse, error) {
	if !p.cfg.Enabled {
		return pluginapi.ModelRegistrationResponse{}, providerDisabledError()
	}
	models, err := p.staticUnion(ctx, req.Plugin.Name)
	if err != nil {
		return pluginapi.ModelRegistrationResponse{}, err
	}
	return pluginapi.ModelRegistrationResponse{Provider: p.providerName(req.Plugin.Name), Models: models}, nil
}

func (p *modelsProvider) StaticModels(ctx context.Context, req pluginapi.StaticModelRequest) (pluginapi.ModelResponse, error) {
	if !p.cfg.Enabled {
		return pluginapi.ModelResponse{}, providerDisabledError()
	}
	models, err := p.staticUnion(ctx, req.Plugin.Name)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	return pluginapi.ModelResponse{Provider: p.providerName(req.Plugin.Name), Models: models}, nil
}

func (p *modelsProvider) staticUnion(ctx context.Context, pluginName string) ([]pluginapi.ModelInfo, error) {
	req := pluginapi.StaticModelRequest{Plugin: pluginapi.Metadata{Name: pluginName}}
	tpResp, err := p.tp.StaticModels(ctx, req)
	if err != nil {
		return nil, err
	}
	paygResp, err := p.payg.StaticModels(ctx, req)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	out := make([]pluginapi.ModelInfo, 0, len(tpResp.Models)+len(paygResp.Models))
	add := func(list []pluginapi.ModelInfo) {
		for _, m := range list {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			out = append(out, cloneModelValue(m))
		}
	}
	add(paygResp.Models)
	add(tpResp.Models)
	return out, nil
}

func (p *modelsProvider) ModelsForAuth(ctx context.Context, req pluginapi.AuthModelRequest) (pluginapi.ModelResponse, error) {
	if !p.cfg.Enabled {
		return pluginapi.ModelResponse{}, providerDisabledError()
	}
	auth, err := parseAuthConfig(p.cfg, req.StorageJSON, req.Metadata)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	catalog := p.payg
	if auth.Plan == planTokenPlan {
		catalog = p.tp
	}
	resp, err := catalog.ModelsForAuth(ctx, req)
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	filtered := make([]pluginapi.ModelInfo, 0, len(resp.Models))
	for _, m := range resp.Models {
		id := strings.TrimPrefix(m.ID, modelNamespace+"/")
		if auth.Plan == planTokenPlan && auth.Edition == "PERSONAL" && tokenPlanTeamOnly[id] {
			continue
		}
		if modelExcluded(id, auth.Excluded) {
			continue
		}
		filtered = append(filtered, cloneModelValue(m))
	}
	resp.Models = filtered
	resp.Provider = providerID
	return resp, nil
}

func modelExcluded(id string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, id); ok {
			return true
		}
	}
	return false
}

type csLocalized string

func (l *csLocalized) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "{") {
			var m map[string]string
			if json.Unmarshal([]byte(s), &m) == nil {
				*l = csLocalized(pickLocalized(m))
				return nil
			}
		}
		*l = csLocalized(s)
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err == nil {
		*l = csLocalized(pickLocalized(m))
		return nil
	}
	*l = ""
	return nil
}

func pickLocalized(m map[string]string) string {
	for _, k := range []string{"en-US", "en_US", "en", "zh-CN", "zh_CN"} {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

type csModelItem struct {
	ModelID      string      `json:"modelId"`
	Provider     string      `json:"provider"`
	Name         csLocalized `json:"name"`
	Description  csLocalized `json:"description"`
	Capabilities []string    `json:"capabilities"`
	Editions     []string    `json:"editions"`
}

type csResponse struct {
	Code            string `json:"code"`
	SuccessResponse *bool  `json:"successResponse"`
	Data            struct {
		Success   *bool  `json:"success"`
		ErrorCode string `json:"errorCode"`
		DataV2    struct {
			Ret  []string `json:"ret"`
			Data struct {
				Code    string `json:"code"`
				Success *bool  `json:"success"`
				Data    struct {
					Total    int           `json:"total"`
					PageNo   int           `json:"pageNo"`
					PageSize int           `json:"pageSize"`
					List     []csModelItem `json:"list"`
				} `json:"data"`
			} `json:"data"`
		} `json:"DataV2"`
	} `json:"data"`
}

func fetchTokenPlanModels(ctx context.Context, client pluginapi.HostHTTPClient, endpoint, region, edition string) ([]pluginapi.ModelInfo, error) {
	if client == nil {
		return nil, modelsFetchError("model discovery client is unavailable")
	}
	const pageSize = 100
	var all []csModelItem
	seen := make(map[string]bool)
	for pageNo := 1; pageNo <= 100; pageNo++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		params := map[string]any{
			"Api": "zeldaHttp.dashscopeModel./zelda/api/v1/modelCenter/listTokenPlanModels",
			"V":   "1.0",
			"Data": map[string]any{
				"input": map[string]any{
					"pageNo":   pageNo,
					"pageSize": pageSize,
					"edition":  edition,
				},
				"cornerstoneParam": map[string]any{
					"protocol":       "V2",
					"console":        "ONE_CONSOLE",
					"xsp_lang":       "en-US",
					"productCode":    "p_efm",
					"switchUserType": 3,
					"consoleSite":    consoleSiteForRegion(region),
				},
			},
		}
		paramsJSON, err := json.Marshal(params)
		if err != nil {
			return nil, modelsFetchError("model discovery request encoding failed")
		}
		form := url.Values{}
		form.Set("params", string(paramsJSON))
		form.Set("region", region)
		headers := make(http.Header)
		headers.Set("Content-Type", "application/x-www-form-urlencoded")
		headers.Set("Accept", "application/json")
		resp, err := client.Do(ctx, pluginapi.HTTPRequest{Method: http.MethodPost, URL: endpoint, Headers: headers, Body: []byte(form.Encode())})
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, modelsFetchError("model discovery fetch failed")
		}
		if len(resp.Body) > providerkit.MaxModelsBody {
			return nil, modelsFetchError("model discovery response exceeds the parse cap")
		}
		var wire csResponse
		if err := json.Unmarshal(resp.Body, &wire); err != nil {
			return nil, modelsFetchError("model discovery response parse failed")
		}
		if wire.Code != "200" || wire.SuccessResponse == nil || !*wire.SuccessResponse {
			return nil, modelsFetchError("model discovery gateway rejected the request")
		}
		if wire.Data.Success == nil || !*wire.Data.Success || (wire.Data.ErrorCode != "" && wire.Data.ErrorCode != "BailianGateway.Login.NotLogined") {
			if wire.Data.ErrorCode == "BailianGateway.Login.NotLogined" {
				return nil, modelsFetchError("model discovery authentication was rejected")
			}
			return nil, modelsFetchError("model discovery gateway did not confirm success")
		}
		if len(wire.Data.DataV2.Ret) == 0 || !strings.HasPrefix(wire.Data.DataV2.Ret[0], "SUCCESS::") {
			return nil, modelsFetchError("model discovery missing successful ret")
		}
		business := wire.Data.DataV2.Data
		if business.Code != "200" || business.Success == nil || !*business.Success {
			return nil, modelsFetchError("model discovery business request failed")
		}
		page := business.Data
		for _, item := range page.List {
			id := strings.TrimSpace(item.ModelID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			all = append(all, item)
		}
		if page.Total > 0 && len(all) >= page.Total {
			break
		}
		if len(page.List) == 0 || (page.Total == 0 && len(page.List) < pageSize) {
			break
		}
		if page.Total > 0 && page.Total <= len(all) {
			break
		}
	}
	out := make([]pluginapi.ModelInfo, 0, len(all))
	for _, item := range all {
		if m, ok := tokenPlanItemToModel(item, edition); ok {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil, modelsFetchError("model discovery returned no chat models")
	}
	return out, nil
}

func tokenPlanItemToModel(item csModelItem, edition string) (pluginapi.ModelInfo, bool) {
	id := strings.TrimSpace(item.ModelID)
	if id == "" {
		return pluginapi.ModelInfo{}, false
	}
	hasTG := false
	hasReasoning := false
	hasVU := false
	for _, c := range item.Capabilities {
		switch strings.ToUpper(strings.TrimSpace(c)) {
		case "TG":
			hasTG = true
		case "REASONING":
			hasReasoning = true
		case "VU":
			hasVU = true
		}
	}
	if !hasTG {
		return pluginapi.ModelInfo{}, false
	}
	if len(item.Editions) > 0 {
		inEdition := false
		for _, e := range item.Editions {
			if strings.EqualFold(strings.TrimSpace(e), edition) {
				inEdition = true
				break
			}
		}
		if !inEdition {
			return pluginapi.ModelInfo{}, false
		}
	}
	m := staticModelInfo(id)
	if strings.TrimSpace(item.Provider) != "" {
		m.OwnedBy = strings.TrimSpace(item.Provider)
	}
	if strings.TrimSpace(string(item.Name)) != "" {
		m.DisplayName = strings.TrimSpace(string(item.Name))
	}
	if strings.TrimSpace(string(item.Description)) != "" {
		m.Description = strings.TrimSpace(string(item.Description))
	}
	if hasVU {
		in := []string{"text"}
		if !containsString(in, "image") {
			in = append(in, "image")
		}
		m.SupportedInputModalities = in
	}
	if hasReasoning {
		if m.Thinking == nil {
			m.Thinking = defaultThinkingSupport(levelsForModel(id), !thinkingOnlyModel(id))
		}
	} else {
		m.Thinking = nil
	}
	return m, true
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func fetchOpenAIModels(ctx context.Context, client pluginapi.HostHTTPClient, endpoint, apiKey string) ([]pluginapi.ModelInfo, error) {
	if client == nil {
		return nil, modelsFetchError("model discovery client is unavailable")
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+apiKey)
	headers.Set("Accept", "application/json")
	resp, err := client.Do(ctx, pluginapi.HTTPRequest{Method: http.MethodGet, URL: endpoint, Headers: headers})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, modelsFetchError("model discovery fetch failed")
	}
	if len(resp.Body) > providerkit.MaxModelsBody {
		return nil, modelsFetchError("model discovery response exceeds the parse cap")
	}
	var raw any
	dec := json.NewDecoder(strings.NewReader(string(resp.Body)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, modelsFetchError("model discovery response parse failed")
	}
	var items []any
	switch root := raw.(type) {
	case map[string]any:
		for _, key := range []string{"data", "models", "result", "items"} {
			if list, ok := root[key].([]any); ok {
				items = list
				break
			}
		}
	case []any:
		items = root
	}
	if items == nil {
		return nil, modelsFetchError("model discovery response parse failed")
	}
	out := make([]pluginapi.ModelInfo, 0, len(items))
	seen := make(map[string]bool)
	for _, item := range items {
		id := ""
		switch v := item.(type) {
		case string:
			id = strings.TrimSpace(v)
		case map[string]any:
			for _, key := range []string{"id", "model", "modelId", "name"} {
				if s, ok := v[key].(string); ok && strings.TrimSpace(s) != "" {
					id = strings.TrimSpace(s)
					break
				}
			}
			if id == "" {
				continue
			}
		default:
			continue
		}
		id = strings.TrimPrefix(id, modelNamespace+"/")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		m := staticModelInfo(id)
		if obj, ok := item.(map[string]any); ok {
			if s, ok := obj["owned_by"].(string); ok && strings.TrimSpace(s) != "" {
				m.OwnedBy = strings.TrimSpace(s)
			}
			if s, ok := obj["object"].(string); ok && strings.TrimSpace(s) != "" {
				m.Object = strings.TrimSpace(s)
			}
			if n := firstPositiveInt(obj, "created"); n > 0 {
				m.Created = n
			}
			if n := firstPositiveInt(obj, "context_length", "context_window", "max_context_tokens"); n > 0 {
				m.ContextLength = n
			}
			if n := firstPositiveInt(obj, "max_output_tokens", "max_completion_tokens"); n > 0 {
				m.MaxCompletionTokens = n
			}
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil, modelsFetchError("model discovery returned no models")
	}
	return out, nil
}

func firstPositiveInt(obj map[string]any, keys ...string) int64 {
	for _, key := range keys {
		v, ok := obj[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case json.Number:
			if i, err := n.Int64(); err == nil && i > 0 {
				return i
			}
		case float64:
			if n > 0 {
				return int64(n)
			}
		case string:
			if i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil && i > 0 {
				return i
			}
		}
	}
	return 0
}
