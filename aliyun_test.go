package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func newMockAliyunClient(t *testing.T) (*aliyunClient, *httptest.Server) {
	t.Helper()
	resetMs := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixMilli()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/token":
			if r.Method != http.MethodPost || !strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				http.Error(w, "bad token request", http.StatusBadRequest)
				return
			}
			_ = r.ParseForm()
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				if r.Form.Get("client_id") == "" || r.Form.Get("code") != "test-code" || r.Form.Get("redirect_uri") != aliyunOAuthRedirectURI || r.Form.Get("code_verifier") == "" {
					http.Error(w, "bad token form", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"aliyun-access","refresh_token":"aliyun-refresh","expires_in":3600,"token_type":"Bearer","scope":"openid /internal/bailian/cli"}`))
			case "refresh_token":
				if r.Form.Get("client_id") == "" || r.Form.Get("refresh_token") != "aliyun-refresh" {
					http.Error(w, "bad refresh form", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{"access_token":"aliyun-access-2","refresh_token":"aliyun-refresh-2","expires_in":7200,"token_type":"Bearer","scope":"openid /internal/bailian/cli"}`))
			default:
				http.Error(w, "bad grant type", http.StatusBadRequest)
			}
		case r.URL.Path == "/v1/exchange":
			if r.Header.Get("Authorization") != "Bearer aliyun-access" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"AccessKeyId":"ak-id","AccessKeySecret":"ak-secret","SecurityToken":"sts-token","Expiration":"2027-01-01T00:00:00Z"}`))
		case r.URL.Path == "/modelstudio/cli/generateAccessToken":
			authz := r.Header.Get("Authorization")
			if !strings.HasPrefix(authz, "ACS3-HMAC-SHA256 Credential=ak-id,SignedHeaders=") || !strings.Contains(authz, "Signature=") {
				http.Error(w, "bad acs3 auth: "+authz, http.StatusUnauthorized)
				return
			}
			if r.Header.Get("x-acs-action") != aliyunCLIAccessTokenAction || r.Header.Get("x-acs-version") != aliyunCLIAccessTokenVersion || r.Header.Get("x-acs-security-token") != "sts-token" {
				http.Error(w, "bad acs3 headers", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"Success":true,"cliAccessToken":"aliyun-cli-token"}`))
		case r.URL.Path == "/cli/api.json":
			if r.Header.Get("Authorization") != "Bearer aliyun-cli-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("action") != "IntlBroadScopeAspnGateway" || r.URL.Query().Get("product") != "sfm_bailian" || r.URL.Query().Get("api") != aliyunTokenPlanUsageAPI {
				http.Error(w, "bad gateway query", http.StatusBadRequest)
				return
			}
			_ = r.ParseForm()
			if r.Form.Get("region") != "ap-southeast-1" || !strings.Contains(r.Form.Get("params"), "BAILIAN_ALIYUN") {
				http.Error(w, "bad gateway form", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"code":"200","successResponse":true,"data":{"success":true,"DataV2":{"ret":["SUCCESS::ok"],"data":{"code":"SUCCESS","success":true,"data":{"per5HourPercentage":0.25,"per5HourResetTime":` +
				itoa(int(resetMs)) + `,"per1WeekPercentage":0.5,"per1WeekResetTime":` + itoa(int(resetMs)) + `,"per1MonthPercentage":0.1,"per1MonthResetTime":` + itoa(int(resetMs)) + `}}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	client := newAliyunClient("international", "ap-southeast-1")
	client.OAuthBase = server.URL
	client.ModelStudioBase = server.URL
	client.ConsoleBase = server.URL
	client.ConsoleAction = "IntlBroadScopeAspnGateway"
	client.HTTPClient = server.Client()
	client.now = func() time.Time { return time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) }
	return client, server
}

func TestAliyunClientOAuthAndTokenPlanUsage(t *testing.T) {
	client, server := newMockAliyunClient(t)
	defer server.Close()

	authURL, state, verifier, err := client.StartAuth()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "signin.alibabacloud.com" || q.Get("client_id") != aliyunClientIDInternational || q.Get("redirect_uri") != aliyunOAuthRedirectURI || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") != state || q.Get("access_type") != "offline" || verifier == "" {
		t.Fatalf("auth url = %s", authURL)
	}
	callback := aliyunOAuthRedirectURI + "?code=test-code&state=" + url.QueryEscape(state)
	code, err := parseAliyunCallback(callback, state)
	if err != nil || code != "test-code" {
		t.Fatalf("parse callback = %q (%v)", code, err)
	}
	if _, err := parseAliyunCallback(aliyunOAuthRedirectURI+"?code=test-code&state=wrong", state); err == nil {
		t.Fatal("wrong state should fail")
	}
	tokens, err := client.ExchangeCode(context.Background(), code, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.AccessToken != "aliyun-access" || tokens.RefreshToken != "aliyun-refresh" || !tokens.ExpiresAt.Equal(time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("tokens = %#v", tokens)
	}
	refreshed, err := client.RefreshTokens(context.Background(), tokens.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.AccessToken != "aliyun-access-2" || refreshed.RefreshToken != "aliyun-refresh-2" || !refreshed.ExpiresAt.Equal(time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("refreshed tokens = %#v", refreshed)
	}
	windows, err := client.FetchTokenPlanUsage(context.Background(), tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 3 {
		t.Fatalf("windows = %#v", windows)
	}
	got := map[string]float64{}
	for _, w := range windows {
		got[w.Cycle] = w.UsedRatio
	}
	if got["5h"] != 0.25 || got["weekly"] != 0.5 || got["monthly"] != 0.1 {
		t.Fatalf("windows map = %#v", got)
	}
	resp := formatAliyunQuota(windows)
	if violations := providerkit.CheckCard(resp); len(violations) > 0 {
		t.Fatalf("card violations: %v", violations)
	}
	if resp.Subscription == nil || resp.Subscription.Plan != "Alibaba Cloud Token Plan" || len(resp.Groups) != 1 || len(resp.Groups[0].Buckets) != 3 {
		t.Fatalf("quota response = %#v", resp)
	}
	if b, _ := findBucket(resp, "5h"); b.RemainingFraction != 0.75 || b.ResetTime != "2026-12-24T00:00:00Z" {
		t.Fatalf("5h bucket = %#v", b)
	}

	// Quota provider uses Alibaba Cloud OAuth path when provider is alibaba.
	now := time.Date(2026, 12, 23, 12, 34, 0, 0, time.UTC)
	cfg := mustConfig(t, "")
	qp := newQuotaProvider(cfg, func() time.Time { return now })
	qp.aliyunForAuth = func(string, string) *aliyunClient { return client }
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_provider":      "alibaba",
		"oauth_site":          "international",
		"oauth_access_token":  "aliyun-access",
		"oauth_refresh_token": "aliyun-refresh",
		"oauth_expires_at":    "2027-01-01T00:00:00Z",
	})
	qresp, err := qp.FetchQuota(context.Background(), pluginapi.QuotaFetchRequest{AuthID: "auth-aliyun", Provider: providerID, StorageJSON: storage})
	if err != nil {
		t.Fatal(err)
	}
	if violations := providerkit.CheckCard(qresp); len(violations) > 0 {
		t.Fatalf("quota card violations: %v", violations)
	}
	if b, ok := findBucket(qresp, "5h"); !ok || b.RemainingFraction != 0.75 {
		t.Fatalf("provider 5h bucket = %#v", b)
	}
}

func TestAuthProviderAlibabaOAuthFlowAndSave(t *testing.T) {
	client, server := newMockAliyunClient(t)
	defer server.Close()
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	ap.aliyunClientFor = func(string, string) *aliyunClient { return client }
	ap.resourceBasePath = func() string { return "/v0/resource/plugins/qwen-alibaba" }

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{Provider: providerID})
	if err != nil {
		t.Fatal(err)
	}
	startBody, _ := json.Marshal(map[string]any{"state": start.State, "region": "ap-southeast-1", "site": "international"})
	startResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/oauth/alibaba/start",
		Body:   startBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var started map[string]any
	_ = json.Unmarshal(startResp.Body, &started)
	authURL, _ := started["authorization_url"].(string)
	if startResp.StatusCode != http.StatusOK || !strings.Contains(authURL, "signin.alibabacloud.com/oauth2/v1/auth") {
		t.Fatalf("alibaba start status=%d body=%s", startResp.StatusCode, startResp.Body)
	}
	u, _ := url.Parse(authURL)
	aliyunState := u.Query().Get("state")
	callbackURL := aliyunOAuthRedirectURI + "?code=test-code&state=" + url.QueryEscape(aliyunState)
	completeBody, _ := json.Marshal(map[string]any{"state": start.State, "region": "ap-southeast-1", "site": "international", "callback_url": callbackURL})
	completeResp, err := ap.HandleManagement(context.Background(), pluginapi.ManagementRequest{
		Method: http.MethodPost,
		Path:   "/v0/management/qwen-alibaba/oauth/alibaba/complete",
		Body:   completeBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	var completed map[string]any
	_ = json.Unmarshal(completeResp.Body, &completed)
	if completeResp.StatusCode != http.StatusOK || completed["status"] != "complete" {
		t.Fatalf("alibaba complete status=%d body=%s", completeResp.StatusCode, completeResp.Body)
	}

	saveBody, _ := json.Marshal(map[string]any{
		"state":     start.State,
		"api_key":   "sk-sp-test-key-123456",
		"label":     "Alibaba OAuth",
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
		t.Fatalf("save status=%d body=%s", saveResp.StatusCode, saveResp.Body)
	}
	polled, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || polled.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("poll = %#v (%v)", polled, err)
	}
	for _, needle := range []string{`"oauth_provider":"qwen"`, `"oauth_source":"alibaba"`, `"oauth_site":"international"`, `"oauth_access_token":"aliyun-access"`, `"oauth_refresh_token":"aliyun-refresh"`} {
		if !strings.Contains(string(polled.Auth.StorageJSON), needle) {
			t.Fatalf("storage missing %s: %s", needle, polled.Auth.StorageJSON)
		}
	}
	if polled.Auth.Metadata["oauth_provider"] != "qwen" || polled.Auth.Metadata["oauth_source"] != "alibaba" || polled.Auth.Metadata["oauth_site"] != "international" {
		t.Fatalf("metadata = %#v", polled.Auth.Metadata)
	}
}

func TestQuotaProviderAlibabaClientArguments(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	qp := newQuotaProvider(cfg, nil)
	client := qp.aliyunClientForAuth("international", "ap-southeast-1")
	if client.Site != "international" || client.Region != "ap-southeast-1" || client.ConsoleAction != "IntlBroadScopeAspnGateway" {
		t.Fatalf("aliyun client = %#v", client)
	}
}

func TestAuthProviderRefreshAlibabaProactivelyAndReplaceStaleMetadata(t *testing.T) {
	client, server := newMockAliyunClient(t)
	defer server.Close()
	client.now = func() time.Time { return time.Now().UTC() }
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	ap.aliyunClientFor = func(string, string) *aliyunClient { return client }
	expiry := time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
	oldExpiry := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_provider":      providerID,
		"oauth_source":        "alibaba",
		"oauth_site":          "international",
		"oauth_access_token":  "aliyun-access",
		"oauth_refresh_token": "aliyun-refresh",
		"oauth_expires_at":    expiry,
		"oauth_connected":     true,
	})
	refreshed, err := ap.RefreshAuth(context.Background(), pluginapi.AuthRefreshRequest{
		AuthID:      "qwen-alibaba.json",
		StorageJSON: storage,
		Metadata: map[string]any{
			"type":                providerID,
			"auth_kind":           "oauth",
			"plan_type":           "token_plan",
			"access_token":        "aliyun-access",
			"refresh_token":       "aliyun-refresh",
			"oauth_provider":      providerID,
			"oauth_source":        "alibaba",
			"oauth_site":          "international",
			"oauth_access_token":  "aliyun-access",
			"oauth_refresh_token": "aliyun-refresh",
			"oauth_expires_at":    oldExpiry,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Auth.Metadata["oauth_access_token"] != "aliyun-access-2" ||
		refreshed.Auth.Metadata["oauth_refresh_token"] != "aliyun-refresh-2" ||
		refreshed.Auth.Metadata["refresh_token"] != "aliyun-refresh-2" ||
		refreshed.Auth.Metadata["access_token"] != "aliyun-access-2" {
		t.Fatalf("refreshed metadata kept stale tokens: %#v", refreshed.Auth.Metadata)
	}
	if refreshed.Auth.Metadata["oauth_expires_at"] == oldExpiry {
		t.Fatalf("refreshed metadata kept stale expiry: %#v", refreshed.Auth.Metadata)
	}
	if refreshed.Auth.Metadata["refresh_interval_seconds"] != aliyunRefreshIntervalSeconds {
		t.Fatalf("refresh_interval_seconds = %#v, want %d", refreshed.Auth.Metadata["refresh_interval_seconds"], aliyunRefreshIntervalSeconds)
	}
	if !refreshed.NextRefreshAfter.After(time.Now().Add(time.Hour)) {
		t.Fatalf("NextRefreshAfter = %v, want proactive refresh before expiry", refreshed.NextRefreshAfter)
	}
	for _, needle := range []string{`"oauth_access_token":"aliyun-access-2"`, `"oauth_refresh_token":"aliyun-refresh-2"`} {
		if !strings.Contains(string(refreshed.Auth.StorageJSON), needle) {
			t.Fatalf("refreshed storage missing %s: %s", needle, refreshed.Auth.StorageJSON)
		}
	}
}
