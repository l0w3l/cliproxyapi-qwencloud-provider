package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	if pageResp.StatusCode != http.StatusOK || !strings.Contains(page, "Qwen/Alibaba Cloud") || strings.Contains(page, "__DEFAULT_REGION__") {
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
	if bytes.Contains(auth.StorageJSON, []byte("oauth_")) {
		t.Fatalf("storage must not contain oauth fields: %s", auth.StorageJSON)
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
