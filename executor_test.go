package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func executorForTest(t *testing.T, cfgYAML, key string, extra map[string]any) (*qwenExecutor, pluginapi.ExecutorRequest) {
	t.Helper()
	cfg := mustConfig(t, cfgYAML)
	auth := parseAuthConfigOK(t, cfg, key, extra)
	return newExecutor(cfg), pluginapi.ExecutorRequest{
		AuthID:       "auth-1",
		AuthProvider: providerID,
		Model:        "qwencloud/qwen3.8-max",
		Format:       "openai",
		StorageJSON:  auth,
	}
}

func parseAuthConfigOK(t *testing.T, cfg *config, key string, extra map[string]any) []byte {
	t.Helper()
	storage := testAuthStorage(t, key, extra)
	if _, err := parseAuthConfig(cfg, storage, nil); err != nil {
		t.Fatalf("auth fixture invalid: %v", err)
	}
	return storage
}

func decodeBody(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body is not JSON object: %v", err)
	}
	return body
}

func TestBuildRequestEndpointAuthAndReasoning(t *testing.T) {
	exec, req := executorForTest(t, "", "sk-test-fixture", nil)
	req.Stream = true
	req.Payload = []byte(`{
		"model":"qwencloud/qwen3.8-max",
		"messages":[{"role":"user","content":"hi"}],
		"reasoning_effort":"high",
		"thinking_budget":1234,
		"preserve_thinking":true,
		"seed":1234567890123456789
	}`)
	out, err := exec.buildRequest(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if out.Method != http.MethodPost {
		t.Fatalf("method = %s", out.Method)
	}
	wantURL := "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions"
	if out.URL != wantURL {
		t.Fatalf("url = %s, want %s", out.URL, wantURL)
	}
	if out.Headers.Get("Authorization") != "Bearer sk-test-fixture" {
		t.Fatalf("authorization = %q", out.Headers.Get("Authorization"))
	}
	if out.Headers.Get("Content-Type") != "application/json" {
		t.Fatalf("content type = %q", out.Headers.Get("Content-Type"))
	}
	body := decodeBody(t, out.Body)
	var model, effort string
	_ = json.Unmarshal(body["model"], &model)
	_ = json.Unmarshal(body["reasoning_effort"], &effort)
	if model != "qwen3.8-max" || effort != "xhigh" {
		t.Fatalf("model=%q effort=%q", model, effort)
	}
	if _, exists := body["thinking_budget"]; exists {
		t.Fatal("thinking_budget must be removed when reasoning_effort is present")
	}
	var enable, preserve bool
	_ = json.Unmarshal(body["enable_thinking"], &enable)
	_ = json.Unmarshal(body["preserve_thinking"], &preserve)
	if !enable || !preserve {
		t.Fatalf("enable=%v preserve=%v", enable, preserve)
	}
	if string(body["seed"]) != "1234567890123456789" {
		t.Fatalf("large integer field altered: %s", body["seed"])
	}
	var streamOpts map[string]bool
	if err := json.Unmarshal(body["stream_options"], &streamOpts); err != nil || !streamOpts["include_usage"] {
		t.Fatalf("stream_options = %s", body["stream_options"])
	}

	// Token Plan endpoint selection via key prefix.
	tpExec, tpReq := executorForTest(t, "", "sk-sp-test-fixture", nil)
	tpReq.Payload = []byte(`{"model":"qwencloud/qwen3.8-max","messages":[{"role":"user","content":"hi"}]}`)
	tpOut, err := tpExec.buildRequest(context.Background(), tpReq)
	if err != nil {
		t.Fatal(err)
	}
	if tpOut.URL != "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1/chat/completions" {
		t.Fatalf("token plan url = %s", tpOut.URL)
	}

	// Custom base URL and explicit plan override.
	customExec, customReq := executorForTest(t, "", "sk-sp-test-fixture", map[string]any{
		"plan_type": "payg",
		"base_url":  "https://custom.example.test/openai/v1/chat/completions",
	})
	customReq.Payload = []byte(`{"model":"qwen3.8-max","messages":[{"role":"user","content":"hi"}]}`)
	customOut, err := customExec.buildRequest(context.Background(), customReq)
	if err != nil {
		t.Fatal(err)
	}
	if customOut.URL != "https://custom.example.test/openai/v1/chat/completions" {
		t.Fatalf("custom url = %s", customOut.URL)
	}
	body = decodeBody(t, customOut.Body)
	_ = json.Unmarshal(body["model"], &model)
	if model != "qwen3.8-max" {
		t.Fatalf("bare model should stay unchanged, got %q", model)
	}
}

func TestBuildRequestRejectsInvalidPayloadAndDisabled(t *testing.T) {
	exec, req := executorForTest(t, "", "sk-test-fixture", nil)
	req.Payload = []byte(`not-json`)
	if _, err := exec.buildRequest(context.Background(), req); err == nil {
		t.Fatal("invalid JSON payload accepted")
	}
	req.Payload = []byte(`{"messages":[]}`)
	req.Model = ""
	if _, err := exec.buildRequest(context.Background(), req); err == nil {
		t.Fatal("missing model accepted")
	}
	disabledCfg := mustConfig(t, "enabled: false\n")
	disabled := newExecutor(disabledCfg)
	req.Model = "qwencloud/qwen3.8-max"
	req.Payload = []byte(`{"model":"qwencloud/qwen3.8-max","messages":[]}`)
	if _, err := disabled.buildRequest(context.Background(), req); err == nil {
		t.Fatal("disabled provider executed")
	}
}

func TestReasoningNormalizationCases(t *testing.T) {
	cases := []struct {
		name         string
		cfgYAML      string
		model        string
		payload      string
		wantEffort   *string
		wantEnable   *bool
		wantBudget   *int64
		wantPreserve *bool
	}{
		{
			name:       "effort none disables thinking",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","reasoning_effort":"none","thinking_budget":500}`,
			wantEnable: boolPtr(false),
		},
		{
			name:       "thinking-only ignores explicit disable and none",
			model:      "glm-5.4",
			payload:    `{"model":"glm-5.4","reasoning_effort":"none","enable_thinking":false}`,
			wantEnable: nil,
		},
		{
			name:       "qwen4 medium maps to high",
			model:      "qwen4-max",
			payload:    `{"model":"qwen4-max","reasoning_effort":"medium"}`,
			wantEffort: strPtr("high"),
			wantEnable: boolPtr(true),
		},
		{
			name:       "qwen3.8 high maps to xhigh",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","reasoning_effort":"high"}`,
			wantEffort: strPtr("xhigh"),
			wantEnable: boolPtr(true),
		},
		{
			name:       "glm 5.4 xhigh maps to max",
			model:      "glm-5.4",
			payload:    `{"model":"glm-5.4","reasoning_effort":"xhigh"}`,
			wantEffort: strPtr("max"),
		},
		{
			name:       "deepseek v4.1 flash 1214 keeps max",
			model:      "deepseek-v4.1-flash-1214",
			payload:    `{"model":"deepseek-v4.1-flash-1214","reasoning_effort":"max"}`,
			wantEffort: strPtr("max"),
			wantEnable: boolPtr(true),
		},
		{
			name:       "deepseek v4.1 flash max maps from low",
			model:      "deepseek-v4.1-flash",
			payload:    `{"model":"deepseek-v4.1-flash","reasoning_effort":"low"}`,
			wantEffort: strPtr("low"),
			wantEnable: boolPtr(true),
		},
		{
			name:       "explicit disable wins over effort",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","reasoning_effort":"high","enable_thinking":false}`,
			wantEnable: boolPtr(false),
		},
		{
			name:       "budget implies thinking",
			model:      "qwen3-max",
			payload:    `{"model":"qwen3-max","thinking_budget":2048}`,
			wantEnable: boolPtr(true),
			wantBudget: int64Ptr(2048),
		},
		{
			name:       "auto effort is dropped",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","reasoning_effort":"auto"}`,
			wantEnable: nil,
		},
		{
			name:         "config defaults applied when absent",
			cfgYAML:      "thinking:\n  reasoning_effort: low\n  preserve_thinking: true\n",
			model:        "qwen3.8-max",
			payload:      `{"model":"qwen3.8-max"}`,
			wantEffort:   strPtr("low"),
			wantEnable:   boolPtr(true),
			wantPreserve: boolPtr(true),
		},
		{
			name:       "explicit effort wins over config disable default",
			cfgYAML:    "thinking:\n  enable_thinking: false\n",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","reasoning_effort":"high"}`,
			wantEffort: strPtr("xhigh"),
			wantEnable: boolPtr(true),
		},
		{
			name:       "config disable default applies when request is silent",
			cfgYAML:    "thinking:\n  enable_thinking: false\n",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max"}`,
			wantEnable: boolPtr(false),
		},
		{
			name:       "explicit disable wins over config effort default",
			cfgYAML:    "thinking:\n  reasoning_effort: high\n",
			model:      "qwen3.8-max",
			payload:    `{"model":"qwen3.8-max","enable_thinking":false}`,
			wantEnable: boolPtr(false),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mustConfig(t, tc.cfgYAML)
			auth, err := parseAuthConfig(cfg, testAuthStorage(t, "sk-test-fixture", nil), nil)
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := prepareChatPayload([]byte(tc.payload), "qwencloud/"+tc.model, auth, false)
			if err != nil {
				t.Fatal(err)
			}
			body := decodeBody(t, out)
			if tc.wantEffort == nil {
				if _, ok := body["reasoning_effort"]; ok {
					t.Errorf("reasoning_effort unexpectedly present: %s", body["reasoning_effort"])
				}
			} else {
				var got string
				if err := json.Unmarshal(body["reasoning_effort"], &got); err != nil || got != *tc.wantEffort {
					t.Errorf("effort = %q (%v), want %q", got, err, *tc.wantEffort)
				}
			}
			if tc.wantEnable == nil {
				if _, ok := body["enable_thinking"]; ok {
					t.Errorf("enable_thinking unexpectedly present: %s", body["enable_thinking"])
				}
			} else {
				var got bool
				if err := json.Unmarshal(body["enable_thinking"], &got); err != nil || got != *tc.wantEnable {
					t.Errorf("enable_thinking = %v (%v), want %v", got, err, *tc.wantEnable)
				}
			}
			if tc.wantBudget == nil {
				if _, ok := body["thinking_budget"]; ok {
					t.Errorf("thinking_budget unexpectedly present: %s", body["thinking_budget"])
				}
			} else {
				var got int64
				if err := json.Unmarshal(body["thinking_budget"], &got); err != nil || got != *tc.wantBudget {
					t.Errorf("thinking_budget = %d (%v), want %d", got, err, *tc.wantBudget)
				}
			}
			if tc.wantPreserve == nil {
				if _, ok := body["preserve_thinking"]; ok {
					t.Errorf("preserve_thinking unexpectedly present")
				}
			} else {
				var got bool
				if err := json.Unmarshal(body["preserve_thinking"], &got); err != nil || got != *tc.wantPreserve {
					t.Errorf("preserve_thinking = %v, want %v", got, *tc.wantPreserve)
				}
				// Conflict guard must always hold.
				if _, hasEffort := body["reasoning_effort"]; hasEffort {
					if _, hasBudget := body["thinking_budget"]; hasBudget {
						t.Errorf("both reasoning_effort and thinking_budget present")
					}
				}
			}
		})
	}
}

func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }
func int64Ptr(v int64) *int64 { return &v }

func TestExecuteRewritesModelAndPreservesReasoning(t *testing.T) {
	exec, req := executorForTest(t, "", "sk-test-fixture", nil)
	req.Payload = []byte(`{"model":"qwencloud/qwen3.8-max","messages":[{"role":"user","content":"hi"}]}`)
	fake := &fakeHTTPClient{do: func(_ context.Context, r pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{"id":"chatcmpl-1","object":"chat.completion","model":"qwen3.8-max","choices":[{"index":0,"message":{"role":"assistant","content":"answer","reasoning_content":"thought"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)}, nil
	}}
	req.HTTPClient = fake
	resp, err := exec.Execute(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		t.Fatal(err)
	}
	var model string
	_ = json.Unmarshal(out["model"], &model)
	if model != "qwencloud/qwen3.8-max" {
		t.Fatalf("response model = %q", model)
	}
	if !strings.Contains(string(resp.Payload), `"reasoning_content":"thought"`) {
		t.Fatalf("reasoning_content lost: %s", resp.Payload)
	}
	if !strings.Contains(string(resp.Payload), `"total_tokens":7`) {
		t.Fatalf("usage lost: %s", resp.Payload)
	}
	if len(fake.requests) != 1 || fake.requests[0].URL != "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions" {
		t.Fatalf("upstream request = %#v", fake.requests)
	}
}

func TestExecuteStreamPreservesFramingAndReasoning(t *testing.T) {
	sseBody := "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":\"qwen3.8-max\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"think\",\"content\":\"\"}}]}\n\n" +
		"data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"model\":\"qwen3.8-max\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"answer\"}}]}\n\n" +
		"data: [DONE]\n\n"

	run := func(path string) []string {
		exec, req := executorForTest(t, "", "sk-test-fixture", nil)
		req.Stream = true
		req.Metadata = map[string]any{"request_path": path}
		req.Payload = []byte(`{"model":"qwencloud/qwen3.8-max","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		fake := &fakeHTTPClient{stream: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPStreamResponse, error) {
			ch := make(chan pluginapi.HTTPStreamChunk, 2)
			ch <- pluginapi.HTTPStreamChunk{Payload: []byte(sseBody)}
			close(ch)
			return pluginapi.HTTPStreamResponse{StatusCode: 200, Headers: http.Header{"Content-Type": {"text/event-stream"}}, Chunks: ch}, nil
		}}
		req.HTTPClient = fake
		streamResp, err := exec.ExecuteStream(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for ch := range streamResp.Chunks {
			if ch.Err != nil {
				t.Fatalf("stream chunk error: %v", ch.Err)
			}
			out = append(out, string(ch.Payload))
		}
		return out
	}

	bare := run("/v1/chat/completions")
	if len(bare) != 2 {
		t.Fatalf("bare chunks = %d: %#v", len(bare), bare)
	}
	for _, chunk := range bare {
		if strings.HasPrefix(chunk, "data:") {
			t.Fatalf("OpenAI chat stream chunk must stay bare JSON: %q", chunk)
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(chunk), &obj); err != nil {
			t.Fatalf("chunk is not JSON: %q (%v)", chunk, err)
		}
		var model string
		_ = json.Unmarshal(obj["model"], &model)
		if model != "qwencloud/qwen3.8-max" {
			t.Fatalf("chunk model = %q", model)
		}
	}
	if !strings.Contains(bare[0], `"reasoning_content":"think"`) {
		t.Fatalf("reasoning_content lost in stream: %q", bare[0])
	}

	translated := run("/v1/messages")
	if len(translated) != 2 {
		t.Fatalf("translated chunks = %d: %#v", len(translated), translated)
	}
	for _, chunk := range translated {
		if !strings.HasPrefix(chunk, "data: ") || !strings.HasSuffix(chunk, "\n\n") {
			t.Fatalf("translated chunk framing changed: %q", chunk)
		}
		if !strings.Contains(chunk, `"model":"qwencloud/qwen3.8-max"`) {
			t.Fatalf("translated chunk model not rewritten: %q", chunk)
		}
	}
}

func TestPrepareHTTPRestrictsHostsAndInjectsAuth(t *testing.T) {
	exec, req := executorForTest(t, "", "sk-test-fixture", nil)
	fake := &fakeHTTPClient{do: func(_ context.Context, r pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(`{"ok":true}`)}, nil
	}}
	baseReq := pluginapi.ExecutorHTTPRequest{
		Method:      http.MethodPost,
		URL:         "https://dashscope-intl.aliyuncs.com/compatible-mode/v1/chat/completions",
		Headers:     http.Header{"Authorization": {"Bearer client-secret"}, "X-Test": {"yes"}},
		Body:        []byte(`{}`),
		StorageJSON: req.StorageJSON,
		HTTPClient:  fake,
	}
	if _, err := exec.HttpRequest(context.Background(), baseReq); err != nil {
		t.Fatal(err)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("calls = %d", len(fake.requests))
	}
	got := fake.requests[0]
	if got.Headers.Get("Authorization") != "Bearer sk-test-fixture" {
		t.Fatalf("authorization = %q", got.Headers.Get("Authorization"))
	}
	if got.Headers.Get("X-Test") != "yes" {
		t.Fatalf("expected benign header preserved")
	}

	evil := baseReq
	evil.URL = "https://evil.example.com/steal"
	_, err := exec.HttpRequest(context.Background(), evil)
	var pe *pluginabi.Error
	if !errors.As(err, &pe) || pe.HTTPStatus != 400 {
		t.Fatalf("evil host error = %v", err)
	}
	if len(fake.requests) != 1 {
		t.Fatal("untrusted host request reached the client")
	}
}

func TestClassifyUpstreamError(t *testing.T) {
	cases := []struct {
		status       int
		body         string
		headers      http.Header
		wantCode     string
		retryable    bool
		scoped       bool
		wantRetrySec int
	}{
		{401, `{"error":{"code":"invalid_api_key","message":"bad key"}}`, nil, "invalid_auth", false, false, 0},
		{403, `{"error":{"message":"Model access denied for this key"}}`, nil, pluginabi.ErrorCodeModelNotFound, false, false, 0},
		{403, `{"error":{"message":"Account is in arrears"}}`, nil, "account_restricted", false, true, 0},
		{403, `{"error":{"message":"forbidden operation"}}`, nil, "permission_denied", false, false, 0},
		{404, `{"error":{"message":"model not found"}}`, nil, pluginabi.ErrorCodeModelNotFound, false, false, 0},
		{429, `{"error":{"code":"Throttling.AllocationQuota","message":"quota exhausted"}}`, http.Header{"Retry-After": {"17"}}, pluginabi.ErrorCodeCredentialQuota, true, true, 17},
		{429, `{"error":{"code":"Throttling.RateLimit","message":"rate limit exceeded"}}`, nil, pluginabi.ErrorCodeTransientRateLimit, true, false, 0},
		{429, `{"error":{"code":"Throttling.RateLimit","message":"too many requests per minute"}}`, nil, pluginabi.ErrorCodeTransientRateLimit, true, false, 0},
		{429, `{"error":{"message":"You have exceeded your monthly quota"}}`, nil, pluginabi.ErrorCodeCredentialQuota, true, true, 0},
		{429, `{"error":{"message":"slow down"}}`, nil, "rate_limited", true, false, 0},
		{500, `{"error":{"message":"internal SUPERSECRETDETAIL"}}`, nil, "upstream_unavailable", true, false, 0},
		{400, `{"error":{"code":"DataInspectionFailed","message":"inappropriate content"}}`, nil, pluginabi.ErrorCodeRequestScoped, false, false, 0},
		{422, `{"error":{"message":"bad parameter"}}`, nil, pluginabi.ErrorCodeRequestScoped, false, false, 0},
	}
	for _, tc := range cases {
		err := classifyUpstreamError(pluginapi.HTTPResponse{StatusCode: tc.status, Headers: tc.headers, Body: []byte(tc.body)})
		var pe *pluginabi.Error
		if !errors.As(err, &pe) {
			t.Fatalf("status %d: not pluginabi.Error: %v", tc.status, err)
		}
		if pe.Code != tc.wantCode || pe.Retryable != tc.retryable || pe.CredentialScoped != tc.scoped || pe.RetryAfterSeconds != tc.wantRetrySec {
			t.Errorf("status %d body %s: got %#v", tc.status, tc.body, pe)
		}
		if pe.HTTPStatus != tc.status {
			t.Errorf("status %d: mapped http status %d", tc.status, pe.HTTPStatus)
		}
		if strings.Contains(pe.Message, "SUPERSECRET") || strings.Contains(pe.Message, "bad key") {
			t.Errorf("unsafe message leaked upstream body: %q", pe.Message)
		}
	}
}
