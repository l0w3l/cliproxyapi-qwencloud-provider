package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func modelMap(models []pluginapi.ModelInfo) map[string]pluginapi.ModelInfo {
	out := make(map[string]pluginapi.ModelInfo, len(models))
	for _, m := range models {
		out[m.ID] = m
	}
	return out
}

func TestTokenPlanFetchParseNamespaceAndCache(t *testing.T) {
	fixture, err := os.ReadFile("testdata/tokenplan-models.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg := mustConfig(t, "refresh_ttl: 1h\n")
	storage := testAuthStorage(t, "sk-sp-test-fixture", nil)
	fake := &fakeHTTPClient{do: func(_ context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.Method != http.MethodPost {
			t.Errorf("method = %s", req.Method)
		}
		if req.URL != cfg.TokenPlanCatalogURL {
			t.Errorf("url = %s", req.URL)
		}
		if !strings.Contains(req.Headers.Get("Content-Type"), "application/x-www-form-urlencoded") {
			t.Errorf("content type = %s", req.Headers.Get("Content-Type"))
		}
		form, err := url.ParseQuery(string(req.Body))
		if err != nil {
			t.Errorf("form parse: %v", err)
		}
		if form.Get("region") != "ap-southeast-1" {
			t.Errorf("region = %q", form.Get("region"))
		}
		var params map[string]any
		if err := json.Unmarshal([]byte(form.Get("params")), &params); err != nil {
			t.Errorf("params JSON: %v", err)
		}
		data, _ := params["Data"].(map[string]any)
		input, _ := data["input"].(map[string]any)
		if input["edition"] != "PERSONAL" || input["pageNo"].(float64) != 1 {
			t.Errorf("input params = %#v", input)
		}
		corner, _ := data["cornerstoneParam"].(map[string]any)
		if corner["consoleSite"] != "QWENCLOUD" || corner["productCode"] != "p_efm" {
			t.Errorf("cornerstone = %#v", corner)
		}
		if req.Headers.Get("Authorization") != "" {
			t.Errorf("token plan catalog request must be unauthenticated")
		}
		return pluginapi.HTTPResponse{StatusCode: 200, Body: fixture}, nil
	}}
	provider := newModelsProvider(cfg)
	req := pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "auth-tp",
		AuthProvider: providerID,
		StorageJSON:  storage,
		HTTPClient:   fake,
	}
	resp, err := provider.ModelsForAuth(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}
	if len(resp.Models) != 18 {
		t.Fatalf("models = %d, want 18", len(resp.Models))
	}
	providerkit.AssertModelNamespace(t, modelNamespace, resp.Models)
	// Raw upstream ids (not namespaced) are what view lookup expects.
	byUpstream := map[string]pluginapi.ModelInfo{}
	for _, m := range resp.Models {
		byUpstream[strings.TrimPrefix(m.ID, modelNamespace+"/")] = m
	}
	if _, ok := byUpstream["qwen-audio-3.0-tts-plus"]; ok {
		t.Fatalf("non-TG model was not filtered out")
	}
	q4 := byUpstream["qwen4-max"]
	if q4.DisplayName != "Qwen4-Max" || q4.Thinking == nil {
		t.Fatalf("qwen4-max metadata = %#v", q4)
	}
	if strings.Join(q4.Thinking.Levels, ",") != "low,high,xhigh" {
		t.Fatalf("qwen4 levels = %#v", q4.Thinking.Levels)
	}
	if !strings.Contains(q4.Description, "next-generation flagship") {
		t.Fatalf("localized description missing: %q", q4.Description)
	}
	if byUpstream["decision-model"].Thinking != nil {
		t.Fatalf("decision-model should not have thinking support")
	}
	if byUpstream["auto"].Thinking == nil {
		t.Fatalf("auto should advertise reasoning")
	}

	// Second call must be served from the plugin TTL cache, not the network.
	if _, err := provider.ModelsForAuth(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if fake.calls != 1 {
		t.Fatalf("calls after cached model request = %d, want 1", fake.calls)
	}
}

func TestTokenPlanStaticFallbackEditionAndAuthExclusions(t *testing.T) {
	cfg := mustConfig(t, "")
	provider := newModelsProvider(cfg)
	personalStorage := testAuthStorage(t, "sk-sp-test-fixture", map[string]any{
		"edition":         "PERSONAL",
		"excluded_models": []any{"qwen4-*"},
	})
	fake := &fakeHTTPClient{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{StatusCode: 503, Body: []byte("upstream down")}, nil
	}}
	resp, err := provider.ModelsForAuth(context.Background(), pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "personal",
		AuthProvider: providerID,
		StorageJSON:  personalStorage,
		HTTPClient:   fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	ids := modelMap(resp.Models)
	if _, ok := ids["qwencloud/qwen4-max"]; ok {
		t.Fatal("auth excluded qwen4-max was served")
	}
	if _, ok := ids["qwencloud/qwen4-35b-a3b"]; ok {
		t.Fatal("auth excluded qwen4-35b-a3b was served")
	}
	if _, ok := ids["qwencloud/qwen3.6-plus"]; ok {
		t.Fatal("personal edition must not serve Team-only qwen3.6-plus")
	}
	if _, ok := ids["qwencloud/qwen3.8-max"]; !ok {
		t.Fatal("qwen3.8-max missing from personal fallback")
	}
	providerkit.AssertModelNamespace(t, modelNamespace, resp.Models)

	teamStorage := testAuthStorage(t, "sk-sp-test-fixture", map[string]any{"edition": "TEAM"})
	resp, err = provider.ModelsForAuth(context.Background(), pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "team",
		AuthProvider: providerID,
		StorageJSON:  teamStorage,
		HTTPClient:   fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	ids = modelMap(resp.Models)
	for _, id := range []string{"qwencloud/qwen3.6-plus", "qwencloud/deepseek-v4-flash", "qwencloud/kimi-k2.7-code"} {
		if _, ok := ids[id]; !ok {
			t.Errorf("team fallback missing %s", id)
		}
	}
}

func TestStaticModelsUnionNamespaceAndNoDuplicates(t *testing.T) {
	cfg := mustConfig(t, "excluded_models: ['qwen3-vl-*']\n")
	provider := newModelsProvider(cfg)
	resp, err := provider.StaticModels(context.Background(), pluginapi.StaticModelRequest{Plugin: pluginapi.Metadata{Name: providerID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Models) < 60 {
		t.Fatalf("static union too small: %d", len(resp.Models))
	}
	providerkit.AssertModelNamespace(t, modelNamespace, resp.Models)
	seen := map[string]bool{}
	for _, m := range resp.Models {
		if seen[m.ID] {
			t.Fatalf("duplicate static model %s", m.ID)
		}
		seen[m.ID] = true
		if strings.HasPrefix(m.ID, "qwencloud/qwen3-vl-") {
			t.Fatalf("deny glob did not filter %s", m.ID)
		}
	}
	for _, id := range []string{"qwencloud/qwen3.8-max", "qwencloud/qwen3-coder-plus", "qwencloud/decision-model", "qwencloud/glm-5.4"} {
		if !seen[id] {
			t.Errorf("static union missing %s", id)
		}
	}
	reg, err := provider.RegisterModels(context.Background(), pluginapi.ModelRegistrationRequest{Plugin: pluginapi.Metadata{Name: providerID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Models) != len(resp.Models) {
		t.Fatalf("RegisterModels count %d != StaticModels count %d", len(reg.Models), len(resp.Models))
	}
}

func TestPaygStaticFallbackAndLiveParsing(t *testing.T) {
	cfg := mustConfig(t, "")
	provider := newModelsProvider(cfg)
	fake := &fakeHTTPClient{}
	storage := testAuthStorage(t, "sk-test-fixture", nil)
	resp, err := provider.ModelsForAuth(context.Background(), pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "payg",
		AuthProvider: providerID,
		StorageJSON:  storage,
		HTTPClient:   fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 0 {
		t.Fatalf("unconfigured PAYG discovery unexpectedly made %d calls", fake.calls)
	}
	providerkit.AssertModelNamespace(t, modelNamespace, resp.Models)
	ids := modelMap(resp.Models)
	if _, ok := ids["qwencloud/qwen3.8-max"]; !ok {
		t.Fatal("PAYG static fallback missing qwen3.8-max")
	}
	if _, ok := ids["qwencloud/qwen3-coder-plus"]; !ok {
		t.Fatal("PAYG static fallback missing qwen3-coder-plus")
	}

	liveCfg := mustConfig(t, "payg_models_url: https://payg.example.test/v1/models\n")
	liveProvider := newModelsProvider(liveCfg)
	liveFake := &fakeHTTPClient{do: func(_ context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		if req.Headers.Get("Authorization") != "Bearer sk-test-fixture" {
			t.Errorf("authorization header not injected")
		}
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(`{"data":[{"id":"custom-chat-model","owned_by":"qwen","context_length":12345,"max_output_tokens":2048}]}`)}, nil
	}}
	liveResp, err := liveProvider.ModelsForAuth(context.Background(), pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "payg-live",
		AuthProvider: providerID,
		StorageJSON:  storage,
		HTTPClient:   liveFake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if liveFake.calls != 1 {
		t.Fatalf("live calls = %d", liveFake.calls)
	}
	if len(liveResp.Models) != 1 {
		t.Fatalf("live models = %#v", liveResp.Models)
	}
	m := liveResp.Models[0]
	if m.ID != "qwencloud/custom-chat-model" || m.ContextLength != 12345 || m.MaxCompletionTokens != 2048 || m.OwnedBy != "qwen" {
		t.Fatalf("live model metadata = %#v", m)
	}
}

func TestTokenPlanPagination(t *testing.T) {
	cfg := mustConfig(t, "")
	provider := newModelsProvider(cfg)
	storage := testAuthStorage(t, "sk-sp-test-fixture", nil)
	fake := &fakeHTTPClient{do: func(_ context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		form, _ := url.ParseQuery(string(req.Body))
		var params struct {
			Data struct {
				Input struct {
					PageNo int `json:"pageNo"`
				} `json:"input"`
			} `json:"Data"`
		}
		_ = json.Unmarshal([]byte(form.Get("params")), &params)
		page := params.Data.Input.PageNo
		items := `[{"modelId":"page-one","provider":"qwen","capabilities":["TG"],"editions":["PERSONAL"]}]`
		if page == 2 {
			items = `[{"modelId":"page-two","provider":"qwen","capabilities":["TG","Reasoning"],"editions":["PERSONAL"]}]`
		}
		body := `{"code":"200","successResponse":true,"data":{"success":true,"DataV2":{"ret":["SUCCESS::ok"],"data":{"code":"200","success":true,"data":{"total":2,"pageNo":` +
			itoa(page) + `,"pageSize":100,"list":` + items + `}}}}}`
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(body)}, nil
	}}
	resp, err := provider.ModelsForAuth(context.Background(), pluginapi.AuthModelRequest{
		Plugin:       pluginapi.Metadata{Name: providerID},
		AuthID:       "paged",
		AuthProvider: providerID,
		StorageJSON:  storage,
		HTTPClient:   fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Fatalf("pagination calls = %d, want 2", fake.calls)
	}
	ids := modelMap(resp.Models)
	if _, ok := ids["qwencloud/page-one"]; !ok {
		t.Fatal("page-one missing")
	}
	if _, ok := ids["qwencloud/page-two"]; !ok {
		t.Fatal("page-two missing")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
