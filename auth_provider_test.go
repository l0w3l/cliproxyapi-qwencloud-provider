package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAuthProviderLoginFlowSaveAndParse(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	resourceBase := "/v0/resource/plugins/qwen-alibaba"
	ap.resourceBasePath = func() string { return resourceBase }

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{Provider: providerID})
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := resourceBase + "/login?state="
	if start.Provider != providerID || start.State == "" || !strings.HasPrefix(start.URL, wantPrefix) || time.Until(start.ExpiresAt) <= 0 {
		t.Fatalf("start = %#v", start)
	}

	pageResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   resourceBase + "/login",
		Query:  url.Values{"state": {start.State}},
	})
	if err != nil {
		t.Fatal(err)
	}
	page := string(pageResp.Body)
	if pageResp.StatusCode != http.StatusOK || !strings.Contains(page, "Qwen/Alibaba Cloud") || strings.Contains(page, "__DEFAULT_REGION__") || strings.Contains(page, "__SESSION_JSON__") {
		t.Fatalf("login page status=%d body=%s", pageResp.StatusCode, page)
	}
	if !strings.Contains(page, "Official Token Plan limits") || !strings.Contains(page, "Connect QwenCloud account") {
		t.Fatalf("login page missing optional OAuth limits step: %s", page)
	}
	logoResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   resourceBase + "/logo.svg",
	})
	if err != nil || logoResp.StatusCode != http.StatusOK || !strings.Contains(logoResp.Headers.Get("Content-Type"), "image/svg+xml") || !strings.Contains(string(logoResp.Body), "<svg") {
		t.Fatalf("logo resource status=%d headers=%v body=%s (%v)", logoResp.StatusCode, logoResp.Headers, logoResp.Body, err)
	}

	// Polling before saving must remain pending.
	pending, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || pending.Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("pending poll = %#v (%v)", pending, err)
	}

	// Invalid key is rejected.
	badBody, _ := json.Marshal(map[string]any{"state": start.State, "api_key": "bad key", "region": "ap-southeast-1"})
	badResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/save",
		Body:   badBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid key status = %d body=%s", badResp.StatusCode, badResp.Body)
	}

	saveBody, _ := json.Marshal(map[string]any{
		"state":     start.State,
		"api_key":   "sk-sp-test-key-123456",
		"label":     "My Token Plan",
		"region":    "ap-southeast-1",
		"edition":   "PERSONAL",
		"plan_type": "auto",
	})
	saveResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/save",
		Body:   saveBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	_ = json.Unmarshal(saveResp.Body, &saved)
	if saveResp.StatusCode != http.StatusOK || saved["ok"] != true || saved["plan_type"] != "token_plan" {
		t.Fatalf("save status=%d body=%s", saveResp.StatusCode, saveResp.Body)
	}
	if saved["base_url"] != "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1" {
		t.Fatalf("saved base_url = %v", saved["base_url"])
	}

	polled, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || polled.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("success poll = %#v (%v)", polled, err)
	}
	auth := polled.Auth
	if auth.Provider != providerID || auth.Label != "My Token Plan" || !strings.HasPrefix(auth.ID, "qwen-") || !strings.HasSuffix(auth.ID, ".json") {
		t.Fatalf("auth = %#v", auth)
	}
	if auth.Metadata["auth_kind"] != "apikey" || auth.Metadata["plan_type"] != "token_plan" || auth.Metadata["region"] != "ap-southeast-1" {
		t.Fatalf("metadata = %#v", auth.Metadata)
	}
	if connected, _ := auth.Metadata["oauth_connected"].(bool); connected {
		t.Fatalf("oauth_connected should be false without account link: %#v", auth.Metadata)
	}
	if !bytes.Contains(auth.StorageJSON, []byte(`"api_key":"sk-sp-test-key-123456"`)) {
		t.Fatalf("storage missing api key: %s", auth.StorageJSON)
	}
	if bytes.Contains(auth.StorageJSON, []byte("oauth_access_token")) || bytes.Contains(auth.StorageJSON, []byte("oauth_refresh_token")) || bytes.Contains(auth.StorageJSON, []byte("oauth_site")) {
		t.Fatalf("storage must not contain oauth token/site fields: %s", auth.StorageJSON)
	}

	// The generated storage must load through the plugin parser like a manual auth file.
	parsed, err := ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{
		Provider: providerID,
		FileName: auth.ID,
		RawJSON:  auth.StorageJSON,
	})
	if err != nil || !parsed.Handled {
		t.Fatalf("parse auth = %#v (%v)", parsed, err)
	}
	if parsed.Auth.Provider != providerID || parsed.Auth.Metadata["plan_type"] != "token_plan" || parsed.Auth.Label != "My Token Plan" {
		t.Fatalf("parsed auth = %#v", parsed.Auth)
	}

	// Manual auth file without auth_kind/plan_type still parses, and non-qwencloud files are ignored.
	manual := testAuthStorage(t, "sk-payg-test-key-123456", map[string]any{"region": "us-east-1"})
	parsed, err = ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{FileName: "manual.json", RawJSON: manual})
	if err != nil || !parsed.Handled || parsed.Auth.Metadata["plan_type"] != "payg" {
		t.Fatalf("manual parse = %#v (%v)", parsed, err)
	}
	// Legacy provider type is still parsed and migrated to provider id qwen.
	legacy := storageJSON(t, map[string]any{"type": "qwencloud", "auth_kind": "apikey", "api_key": "sk-legacy-key-123456"})
	parsed, err = ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{FileName: "qwencloud-legacy.json", RawJSON: legacy})
	if err != nil || !parsed.Handled || parsed.Auth.Provider != providerID {
		t.Fatalf("legacy parse = %#v (%v)", parsed, err)
	}
	other := []byte(`{"type":"codex","api_key":"sk-x"}`)
	if parsed, err := ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{RawJSON: other}); err != nil || parsed.Handled {
		t.Fatalf("foreign auth handled = %#v (%v)", parsed, err)
	}

	refreshed, err := ap.RefreshAuth(context.Background(), pluginapi.AuthRefreshRequest{
		AuthID:      auth.ID,
		StorageJSON: auth.StorageJSON,
		Metadata:    auth.Metadata,
		Attributes:  auth.Attributes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Auth.ID != auth.ID || !bytes.Equal(refreshed.Auth.StorageJSON, auth.StorageJSON) || refreshed.NextRefreshAfter.IsZero() {
		t.Fatalf("refreshed = %#v", refreshed)
	}
}

func TestAuthProviderOAuthAccountLinkAndSave(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cli/device/code":
			if r.Method != http.MethodPost || r.URL.Query().Get("client_id") == "" || r.URL.Query().Get("code_challenge") == "" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Token":"dev-token","VerificationUrl":"https://example.test/verify","ExpiresIn":600,"Interval":2}}`))
		case "/cli/device/token":
			if r.URL.Query().Get("token") != "dev-token" {
				http.Error(w, "bad token", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Status":"complete","Credentials":{"AccessToken":"oauth-access","RefreshToken":"oauth-refresh","ExpireTime":"2027-01-01T00:00:00Z","User":{"Email":"user@example.test","AliyunId":"aliyun-1"}}}}`))
		case "/api/account/info.json":
			_, _ = w.Write([]byte(`{"data":{"aliyunId":"aliyun-1","email":"user@example.test"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := newControlClient("ap-southeast-1")
	client.AuthEndpoint = server.URL
	client.APIEndpoint = server.URL
	client.CsDataEndpoint = server.URL
	client.HTTPClient = server.Client()

	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	ap.controlForRegion = func(string) *controlClient { return client }
	ap.resourceBasePath = func() string { return "/v0/resource/plugins/qwen-alibaba" }

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{Provider: providerID})
	if err != nil {
		t.Fatal(err)
	}
	startBody, _ := json.Marshal(map[string]any{"state": start.State, "region": "ap-southeast-1"})
	startResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/oauth/start",
		Body:   startBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var startedOAuth map[string]any
	_ = json.Unmarshal(startResp.Body, &startedOAuth)
	if startResp.StatusCode != http.StatusOK || startedOAuth["verification_url"] != "https://example.test/verify" {
		t.Fatalf("oauth start status=%d body=%s", startResp.StatusCode, startResp.Body)
	}

	pollResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/oauth/poll",
		Body:   startBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var polledOAuth map[string]any
	_ = json.Unmarshal(pollResp.Body, &polledOAuth)
	if pollResp.StatusCode != http.StatusOK || polledOAuth["status"] != "complete" {
		t.Fatalf("oauth poll status=%d body=%s", pollResp.StatusCode, pollResp.Body)
	}

	saveBody, _ := json.Marshal(map[string]any{
		"state":     start.State,
		"api_key":   "sk-sp-test-key-123456",
		"label":     "OAuth Token Plan",
		"region":    "ap-southeast-1",
		"edition":   "PERSONAL",
		"plan_type": "auto",
	})
	saveResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/save",
		Body:   saveBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	_ = json.Unmarshal(saveResp.Body, &saved)
	if saveResp.StatusCode != http.StatusOK || saved["oauth_connected"] != true {
		t.Fatalf("save with oauth status=%d body=%s", saveResp.StatusCode, saveResp.Body)
	}
	polled, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || polled.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("login poll = %#v (%v)", polled, err)
	}
	auth := polled.Auth
	if connected, _ := auth.Metadata["oauth_connected"].(bool); !connected {
		t.Fatalf("oauth_connected metadata missing: %#v", auth.Metadata)
	}
	if auth.Metadata["email"] != "user@example.test" {
		t.Fatalf("email metadata missing: %#v", auth.Metadata)
	}
	for _, needle := range []string{`"oauth_access_token":"oauth-access"`, `"oauth_refresh_token":"oauth-refresh"`, `"oauth_client_id":"`, `"email":"user@example.test"`} {
		if !bytes.Contains(auth.StorageJSON, []byte(needle)) {
			t.Fatalf("storage missing %s: %s", needle, auth.StorageJSON)
		}
	}
	if auth.Metadata["access_token"] != "oauth-access" || auth.Metadata["refresh_token"] != "oauth-refresh" {
		t.Fatalf("standard oauth metadata missing: %#v", auth.Metadata)
	}
	if auth.Metadata["auth_kind"] != "oauth" {
		t.Fatalf("auth_kind = %#v, want oauth for connected OAuth session", auth.Metadata["auth_kind"])
	}
	if !bytes.Contains(auth.StorageJSON, []byte(`"auth_kind":"oauth"`)) {
		t.Fatalf("storage auth_kind = %s, want oauth", auth.StorageJSON)
	}
	if got, ok := auth.Metadata["refresh_interval_seconds"].(int64); !ok || got <= 0 {
		t.Fatalf("refresh_interval_seconds = %#v", auth.Metadata["refresh_interval_seconds"])
	}
	wantExpiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if !auth.NextRefreshAfter.Equal(wantExpiry) {
		t.Fatalf("NextRefreshAfter = %v, want %v", auth.NextRefreshAfter, wantExpiry)
	}
}

func TestAuthProviderRefreshExpiredQwenCloudReturnsSignInRequired(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_provider":     "qwencloud",
		"oauth_site":         "international",
		"oauth_access_token": "expired-access",
		"oauth_expires_at":   "2020-01-01T00:00:00Z",
		"oauth_connected":    true,
	})
	_, err := ap.RefreshAuth(context.Background(), pluginapi.AuthRefreshRequest{
		AuthID:      "qwen-c3b4031fc2.json",
		StorageJSON: storage,
		Metadata: map[string]any{
			"type":         providerID,
			"auth_kind":    "apikey",
			"plan_type":    "token_plan",
			"access_token": "expired-access",
		},
	})
	var pluginErr *pluginabi.Error
	if !errors.As(err, &pluginErr) || pluginErr.HTTPStatus != http.StatusUnauthorized || pluginErr.Code != "refresh_token_expired" {
		t.Fatalf("RefreshAuth error = %#v, want terminal 401 refresh_token_expired", err)
	}
	if !strings.Contains(pluginErr.Message, "reconnect") {
		t.Fatalf("RefreshAuth message = %q", pluginErr.Message)
	}
}

func TestAuthProviderRefreshAlibabaCloudSession(t *testing.T) {
	client, server := newMockAliyunClient(t)
	defer server.Close()
	client.now = func() time.Time { return time.Now().UTC() }
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	ap.aliyunClientFor = func(string, string) *aliyunClient { return client }
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_provider":      "alibaba",
		"oauth_site":          "international",
		"oauth_access_token":  "aliyun-access",
		"oauth_refresh_token": "aliyun-refresh",
		"oauth_expires_at":    "2020-01-01T00:00:00Z",
		"oauth_connected":     true,
	})
	refreshed, err := ap.RefreshAuth(context.Background(), pluginapi.AuthRefreshRequest{
		AuthID:      "qwen-c3b4031fc2.json",
		StorageJSON: storage,
		Metadata: map[string]any{
			"type":          providerID,
			"auth_kind":     "apikey",
			"plan_type":     "token_plan",
			"access_token":  "aliyun-access",
			"refresh_token": "aliyun-refresh",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Auth.Metadata["access_token"] != "aliyun-access-2" || refreshed.Auth.Metadata["refresh_token"] != "aliyun-refresh-2" {
		t.Fatalf("refreshed metadata = %#v", refreshed.Auth.Metadata)
	}
	if refreshed.Auth.Metadata["auth_kind"] != "oauth" {
		t.Fatalf("refreshed auth_kind = %#v, want oauth", refreshed.Auth.Metadata["auth_kind"])
	}
	for _, needle := range []string{`"oauth_access_token":"aliyun-access-2"`, `"oauth_refresh_token":"aliyun-refresh-2"`, `"oauth_expires_at":"`} {
		if !bytes.Contains(refreshed.Auth.StorageJSON, []byte(needle)) {
			t.Fatalf("refreshed storage missing %s: %s", needle, refreshed.Auth.StorageJSON)
		}
	}
	if !refreshed.NextRefreshAfter.After(time.Now()) {
		t.Fatalf("NextRefreshAfter = %v, want future", refreshed.NextRefreshAfter)
	}
}

func TestAuthProviderManualOAuthSessionUsesOAuthKind(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	expiry := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_provider":     "qwencloud",
		"oauth_site":         "international",
		"oauth_access_token": "manual-oauth-access",
		"oauth_expires_at":   expiry.Format(time.RFC3339),
		"oauth_connected":    true,
	})
	parsed, err := ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{
		Provider: providerID,
		FileName: "qwen-manual.json",
		RawJSON:  storage,
	})
	if err != nil || !parsed.Handled {
		t.Fatalf("parse auth = %#v (%v)", parsed, err)
	}
	if parsed.Auth.Metadata["auth_kind"] != "oauth" || parsed.Auth.Metadata["access_token"] != "manual-oauth-access" {
		t.Fatalf("metadata = %#v", parsed.Auth.Metadata)
	}
	if !parsed.Auth.NextRefreshAfter.Equal(expiry) {
		t.Fatalf("NextRefreshAfter = %v, want %v", parsed.Auth.NextRefreshAfter, expiry)
	}
	// Existing auth files whose stored auth_kind is already oauth must still parse.
	oauthStorage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"auth_kind":          "oauth",
		"oauth_provider":     "qwencloud",
		"oauth_access_token": "manual-oauth-access",
		"oauth_expires_at":   expiry.Format(time.RFC3339),
	})
	if parsed, err := ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{Provider: providerID, FileName: "qwen-oauth.json", RawJSON: oauthStorage}); err != nil || !parsed.Handled || parsed.Auth.Metadata["auth_kind"] != "oauth" {
		t.Fatalf("oauth-kind parse = %#v (%v)", parsed, err)
	}
}

func TestStartLoginUsesManagementOriginForRecovery(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	resourceBase := "/v0/resource/plugins/qwen-alibaba"
	ap.resourceBasePath = func() string { return resourceBase }

	// The Management UI loads the plugin logo/resource with a same-origin Referer.
	logo, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method:  http.MethodGet,
		Path:    resourceBase + "/logo.svg",
		Headers: http.Header{"Referer": []string{"https://cli.example.test/auth-files"}},
	})
	if err != nil || logo.StatusCode != http.StatusOK {
		t.Fatalf("logo resource = %#v (%v)", logo, err)
	}
	// Conflicting Origin/Referer must not replace the learned origin.
	_, _ = ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method:  http.MethodGet,
		Path:    resourceBase + "/logo.svg",
		Headers: http.Header{"Origin": []string{"https://evil.example"}, "Referer": []string{"https://other.example/"}},
	})

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := "https://cli.example.test" + resourceBase + "/login?state="
	if !strings.HasPrefix(start.URL, wantPrefix) {
		t.Fatalf("recovery login URL = %q, want prefix %q", start.URL, wantPrefix)
	}
	u, err := url.Parse(start.URL)
	if err != nil || u.Query().Get("state") != start.State {
		t.Fatalf("recovery login URL state mismatch: %q (%v)", start.URL, err)
	}
}

func TestStartLoginURLAbsoluteFallbacksAndOverride(t *testing.T) {
	resourceBase := "/v0/resource/plugins/qwen-alibaba"

	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	ap.resourceBasePath = func() string { return resourceBase }

	// Ordinary OAuth page starts (is_webui metadata) may keep a relative URL when no origin is known.
	normal, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
		Metadata: map[string]any{"is_webui": "true"},
	})
	if err != nil || !strings.HasPrefix(normal.URL, resourceBase+"/login?state=") {
		t.Fatalf("normal login URL = %#v (%v)", normal, err)
	}
	// Targeted recovery POSTs have no is_webui metadata and need an absolute URL.
	recovery, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
	})
	if err != nil || !strings.HasPrefix(recovery.URL, "http://127.0.0.1:8317"+resourceBase+"/login?state=") {
		t.Fatalf("fallback recovery login URL = %#v (%v)", recovery, err)
	}

	overrideCfg := mustConfig(t, "region: ap-southeast-1\npublic_base_url: https://public.example.test/prefix/\n")
	override := newAuthProvider(overrideCfg)
	defer override.Close()
	override.resourceBasePath = func() string { return resourceBase }
	start, err := override.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{Provider: providerID})
	if err != nil || !strings.HasPrefix(start.URL, "https://public.example.test/prefix"+resourceBase+"/login?state=") {
		t.Fatalf("public_base_url login URL = %#v (%v)", start, err)
	}
}

func TestParseConfigRejectsInvalidPublicBaseURL(t *testing.T) {
	for _, raw := range []string{
		"public_base_url: ftp://example.test\n",
		"public_base_url: https://user:pass@example.test\n",
		"public_base_url: https://example.test/?x=1\n",
		"public_base_url: https://example.test/#frag\n",
		"public_base_url: not-a-url\n",
	} {
		if _, err := parseConfig([]byte(raw)); err == nil {
			t.Fatalf("parseConfig(%q) succeeded, want error", raw)
		}
	}
}

func TestAuthDataMapsAliyunIDToEmailIdentity(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	raw := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"plan_type":        "token_plan",
		"aliyun_id":        "bulavs*******@gmail.com",
		"oauth_provider":   "qwencloud",
		"oauth_expires_at": "2026-12-27T17:52:52Z",
	})
	data, err := authDataFromFields(cfg, map[string]any{
		"type":             providerID,
		"api_key":          "sk-sp-test-key-123456",
		"plan_type":        "token_plan",
		"aliyun_id":        "bulavs*******@gmail.com",
		"oauth_provider":   "qwencloud",
		"oauth_expires_at": "2026-12-27T17:52:52Z",
	}, "qwen-ab6e9421e4.json", "qwen-ab6e9421e4.json", raw)
	if err != nil {
		t.Fatal(err)
	}
	if data.Metadata["email"] != "bulavs*******@gmail.com" || data.Metadata["aliyun_id"] != "bulavs*******@gmail.com" {
		t.Fatalf("identity metadata = %#v", data.Metadata)
	}
}

func TestPublicOriginPersistsFromManagementRequest(t *testing.T) {
	dir := t.TempDir()
	resourceBase := "/v0/resource/plugins/qwen-alibaba"
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	ap.resourceBasePath = func() string { return resourceBase }

	if _, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		Host:     pluginapi.HostConfigSummary{AuthDir: dir},
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
	}); err != nil {
		t.Fatal(err)
	}
	// An authenticated management route records the browser origin and persists it.
	_, _ = ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method:  http.MethodPost,
		Path:    "/v0/management/qwen-alibaba/save",
		Headers: http.Header{"Origin": []string{"https://trusted.example.test"}},
		Body:    []byte(`{}`),
	})
	raw, err := os.ReadFile(filepath.Join(dir, publicOriginFileName))
	if err != nil || strings.TrimSpace(string(raw)) != "https://trusted.example.test" {
		t.Fatalf("persisted origin = %q (%v)", raw, err)
	}

	// A fresh plugin instance loads the persisted origin before any resource request.
	next := newAuthProvider(cfg)
	defer next.Close()
	next.resourceBasePath = func() string { return resourceBase }
	start, err := next.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		Host:     pluginapi.HostConfigSummary{AuthDir: dir},
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
		Metadata: map[string]any{"is_webui": "true"},
	})
	if err != nil || !strings.HasPrefix(start.URL, "https://trusted.example.test"+resourceBase+"/login?state=") {
		t.Fatalf("persisted-origin login URL = %#v (%v)", start, err)
	}
}

func TestRecoveryLoginReusesStoredCredential(t *testing.T) {
	dir := t.TempDir()
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	expired := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	future := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	fields := map[string]any{
		"type":               providerID,
		"auth_kind":          "oauth",
		"api_key":            "sk-sp-existing-key-123456",
		"region":             "cn-beijing",
		"edition":            "TEAM",
		"plan_type":          "token_plan",
		"label":              "Existing plan",
		"base_url":           "https://custom.example.test/v1",
		"oauth_provider":     "qwencloud",
		"oauth_site":         "international",
		"oauth_access_token": "old-access",
		"oauth_expires_at":   expired,
		"email":              "user@example.test",
		"aliyun_id":          "user@example.test",
	}
	raw := storageJSON(t, fields)
	if err := os.WriteFile(filepath.Join(dir, "qwen-existing.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	resourceBase := "/v0/resource/plugins/qwen-alibaba"
	ap := newAuthProvider(cfg)
	defer ap.Close()
	ap.resourceBasePath = func() string { return resourceBase }

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		Host:     pluginapi.HostConfigSummary{AuthDir: dir},
		BaseURL:  "http://127.0.0.1:8317/v8/management/oauth/callback",
	})
	if err != nil {
		t.Fatal(err)
	}
	pageResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodGet,
		Path:   resourceBase + "/login",
		Query:  url.Values{"state": {start.State}},
	})
	if err != nil || pageResp.StatusCode != http.StatusOK {
		t.Fatalf("login page status=%d (%v)", pageResp.StatusCode, err)
	}
	page := string(pageResp.Body)
	if !strings.Contains(page, `"recovery":true`) || !strings.Contains(page, `"label":"Existing plan"`) || !strings.Contains(page, `"region":"cn-beijing"`) {
		t.Fatalf("login page missing recovery session data: %s", page)
	}
	if strings.Contains(page, "__SESSION_JSON__") {
		t.Fatal("login page left __SESSION_JSON__ placeholder")
	}

	// Complete OAuth in this login session and save without sending any API key.
	sess := ap.getSession(start.State)
	if sess == nil || sess.recoveryBase == nil {
		t.Fatalf("session did not select recovery base: %#v", sess)
	}
	sess.mu.Lock()
	sess.oauthToken = "new-access"
	sess.oauthRefresh = ""
	sess.oauthExpires = future
	sess.oauthProvider = "qwencloud"
	sess.oauthSite = "international"
	sess.oauthRegion = "cn-beijing"
	sess.oauthComplete = true
	sess.oauthUser = controlUser{Email: "user@example.test", AliyunID: "user@example.test"}
	sess.mu.Unlock()
	saveBody, _ := json.Marshal(map[string]any{"state": start.State, "use_existing": true})
	saveResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/save",
		Body:   saveBody,
	})
	if err != nil || saveResp.StatusCode != http.StatusOK {
		t.Fatalf("recovery save status=%d body=%s (%v)", saveResp.StatusCode, saveResp.Body, err)
	}
	poll, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || poll.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("recovery poll = %#v (%v)", poll, err)
	}
	if poll.Auth.ID != "qwen-existing.json" || poll.Auth.FileName != "qwen-existing.json" {
		t.Fatalf("recovery auth identity = %q/%q", poll.Auth.ID, poll.Auth.FileName)
	}
	var stored map[string]any
	if err := json.Unmarshal(poll.Auth.StorageJSON, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["api_key"] != "sk-sp-existing-key-123456" || stored["region"] != "cn-beijing" || stored["edition"] != "TEAM" ||
		stored["plan_type"] != "token_plan" || stored["label"] != "Existing plan" || stored["base_url"] != "https://custom.example.test/v1" {
		t.Fatalf("recovery storage did not preserve fields: %#v", stored)
	}
	if stored["oauth_access_token"] != "new-access" || stored["oauth_expires_at"] != future || stored["auth_kind"] != "oauth" {
		t.Fatalf("recovery storage did not update OAuth: %#v", stored)
	}
	if stored["oauth_refresh_token"] != "" {
		t.Fatalf("recovery storage kept stale refresh token: %#v", stored)
	}
	for _, key := range []string{"oauth_access_token", "oauth_refresh_token", "oauth_expires_at", "oauth_client_id", "oauth_provider", "oauth_source", "oauth_site", "oauth_connected"} {
		if _, exists := poll.Auth.Metadata[key]; !exists {
			t.Fatalf("recovery metadata missing %q: %#v", key, poll.Auth.Metadata)
		}
	}
	if poll.Auth.Metadata["oauth_access_token"] != "new-access" || poll.Auth.Metadata["oauth_expires_at"] != future || poll.Auth.Metadata["oauth_refresh_token"] != "" {
		t.Fatalf("recovery OAuth metadata = %#v", poll.Auth.Metadata)
	}
	if poll.Auth.Metadata["oauth_provider"] != providerID || poll.Auth.Metadata["oauth_source"] != "qwencloud" {
		t.Fatalf("recovery oauth provider/source metadata = %#v", poll.Auth.Metadata)
	}
}

func TestRecoveryLoginWithoutOAuthKeepsKeyAndClearsExpiredSession(t *testing.T) {
	dir := t.TempDir()
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	expired := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	raw := storageJSON(t, map[string]any{
		"type":               providerID,
		"auth_kind":          "oauth",
		"api_key":            "sk-sp-existing-key-123456",
		"region":             "ap-southeast-1",
		"plan_type":          "token_plan",
		"oauth_provider":     "qwencloud",
		"oauth_access_token": "old-access",
		"oauth_expires_at":   expired,
	})
	if err := os.WriteFile(filepath.Join(dir, "qwen-existing.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ap := newAuthProvider(cfg)
	defer ap.Close()
	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{
		Provider: providerID,
		Host:     pluginapi.HostConfigSummary{AuthDir: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	saveBody, _ := json.Marshal(map[string]any{"state": start.State})
	saveResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/save",
		Body:   saveBody,
	})
	if err != nil || saveResp.StatusCode != http.StatusOK {
		t.Fatalf("recovery save status=%d body=%s (%v)", saveResp.StatusCode, saveResp.Body, err)
	}
	poll, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || poll.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("recovery poll = %#v (%v)", poll, err)
	}
	var stored map[string]any
	if err := json.Unmarshal(poll.Auth.StorageJSON, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["api_key"] != "sk-sp-existing-key-123456" || stored["auth_kind"] != "apikey" {
		t.Fatalf("recovery without OAuth storage = %#v", stored)
	}
	if _, exists := stored["oauth_access_token"]; exists {
		t.Fatalf("recovery without OAuth kept expired access token: %#v", stored)
	}
	if value, exists := poll.Auth.Metadata["oauth_access_token"]; !exists || value != "" {
		t.Fatalf("recovery without OAuth metadata access token = %#v", poll.Auth.Metadata)
	}
	if value, exists := poll.Auth.Metadata["oauth_expires_at"]; !exists || value != "" {
		t.Fatalf("recovery without OAuth metadata expiry = %#v", poll.Auth.Metadata)
	}
}

func TestAlibabaOAuthClientIDMigratesLegacyOAuthProvider(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	raw := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"auth_kind":           "oauth",
		"oauth_provider":      "qwencloud",
		"oauth_client_id":     aliyunClientIDInternational,
		"oauth_refresh_token": "aliyun-refresh",
		"oauth_access_token":  "aliyun-access",
		"oauth_expires_at":    "2026-12-31T00:52:54Z",
		"oauth_site":          "international",
	})
	ac, err := parseAuthConfig(cfg, raw, map[string]any{
		"oauth_provider": "qwencloud",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ac.OAuthProvider != "alibaba" {
		t.Fatalf("legacy Alibaba credential parsed as oauth provider %q", ac.OAuthProvider)
	}
	parsed, err := ap.ParseAuth(context.Background(), pluginapi.AuthParseRequest{
		Provider: providerID,
		FileName: "qwen-existing.json",
		RawJSON:  raw,
	})
	if err != nil || !parsed.Handled {
		t.Fatalf("parse = %#v (%v)", parsed, err)
	}
	if parsed.Auth.Metadata["oauth_provider"] != providerID || parsed.Auth.Metadata["oauth_source"] != "alibaba" {
		t.Fatalf("migrated metadata = %#v", parsed.Auth.Metadata)
	}
}
