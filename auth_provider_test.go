package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestAuthProviderLoginFlowSaveAndParse(t *testing.T) {
	cfg := mustConfig(t, "region: ap-southeast-1\n")
	ap := newAuthProvider(cfg)
	defer ap.Close()

	start, err := ap.StartLogin(context.Background(), pluginapi.AuthLoginStartRequest{Provider: providerID})
	if err != nil {
		t.Fatal(err)
	}
	if start.Provider != providerID || start.State == "" || !strings.HasPrefix(start.URL, "http://127.0.0.1:") || time.Until(start.ExpiresAt) <= 0 {
		t.Fatalf("start = %#v", start)
	}

	pageResp, err := http.Get(start.URL)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(pageResp.Body)
	pageResp.Body.Close()
	if pageResp.StatusCode != http.StatusOK || !strings.Contains(string(page), "QwenCloud / Alibaba Cloud") {
		t.Fatalf("login page status=%d body=%s", pageResp.StatusCode, page)
	}
	if strings.Contains(string(page), "__DEFAULT_REGION__") {
		t.Fatal("default region placeholder was not replaced")
	}

	// Polling before saving must remain pending.
	pending, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || pending.Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("pending poll = %#v (%v)", pending, err)
	}

	// Invalid key is rejected by the local server.
	badBody := `{"api_key":"bad key","region":"ap-southeast-1"}`
	resp, err := http.Post(start.URL[:strings.Index(start.URL, "/login")]+"/api/save?state="+start.State, "application/json", strings.NewReader(badBody))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid key status = %d", resp.StatusCode)
	}

	saveBody, _ := json.Marshal(map[string]any{
		"api_key":   "sk-sp-test-key-123456",
		"label":     "My Token Plan",
		"region":    "ap-southeast-1",
		"edition":   "PERSONAL",
		"plan_type": "auto",
	})
	resp, err = http.Post(start.URL[:strings.Index(start.URL, "/login")]+"/api/save?state="+start.State, "application/json", bytes.NewReader(saveBody))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&saved)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || saved["ok"] != true || saved["plan_type"] != "token_plan" {
		t.Fatalf("save status=%d body=%#v", resp.StatusCode, saved)
	}
	if saved["base_url"] != "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1" {
		t.Fatalf("saved base_url = %v", saved["base_url"])
	}

	polled, err := ap.PollLogin(context.Background(), pluginapi.AuthLoginPollRequest{State: start.State})
	if err != nil || polled.Status != pluginapi.AuthLoginStatusSuccess {
		t.Fatalf("success poll = %#v (%v)", polled, err)
	}
	auth := polled.Auth
	if auth.Provider != providerID || auth.Label != "My Token Plan" || !strings.HasPrefix(auth.ID, "qwencloud-") || !strings.HasSuffix(auth.ID, ".json") {
		t.Fatalf("auth = %#v", auth)
	}
	if auth.Metadata["auth_kind"] != "apikey" || auth.Metadata["plan_type"] != "token_plan" || auth.Metadata["region"] != "ap-southeast-1" {
		t.Fatalf("metadata = %#v", auth.Metadata)
	}
	if !bytes.Contains(auth.StorageJSON, []byte(`"api_key":"sk-sp-test-key-123456"`)) {
		t.Fatalf("storage missing api key: %s", auth.StorageJSON)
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
