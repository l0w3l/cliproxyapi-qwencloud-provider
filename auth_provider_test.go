package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAuthProviderLoginFlowSaveAndParse(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()
	resourceBase := "/v0/resource/plugins/qwencloud-apikey"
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
	if !strings.Contains(page, "No OAuth") || strings.Contains(page, "Connect account for quota") {
		t.Fatalf("login page still advertises OAuth: %s", page)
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
		Path:   "/v0/management/qwencloud-apikey/save",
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
		Path:   "/v0/management/qwencloud-apikey/save",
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
	if _, exists := auth.Metadata["oauth_connected"]; exists {
		t.Fatalf("oauth metadata must not exist: %#v", auth.Metadata)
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
