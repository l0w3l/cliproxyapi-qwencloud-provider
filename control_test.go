package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func csBusiness(data any) []byte {
	rawData, _ := json.Marshal(data)
	envelope := map[string]any{
		"code":            "200",
		"successResponse": true,
		"data": map[string]any{
			"success":   true,
			"errorCode": "",
			"DataV2": map[string]any{
				"ret": []string{"SUCCESS::ok"},
				"data": map[string]any{
					"code":    "SUCCESS",
					"success": true,
					"data":    json.RawMessage(rawData),
				},
			},
		},
	}
	out, _ := json.Marshal(envelope)
	return out
}

func TestControlClientDeviceFlowAndQuota(t *testing.T) {
	resetMs := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixMilli()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cli/device/code":
			if r.Method != http.MethodPost || r.URL.Query().Get("client_id") == "" || r.URL.Query().Get("code_challenge") == "" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Token":"dev-token","VerificationUrl":"https://example.test/verify","ExpiresIn":600,"Interval":2}}`))
		case r.URL.Path == "/cli/device/token":
			if r.URL.Query().Get("token") != "dev-token" {
				http.Error(w, "bad token", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"Success":true,"Data":{"Status":"complete","Credentials":{"AccessToken":"oauth-access","RefreshToken":"oauth-refresh","ExpireTime":"2027-01-01T00:00:00Z","User":{"Email":"user@example.test","AliyunId":"aliyun-1"}}}}`))
		case r.URL.Path == "/api/account/info.json":
			_, _ = w.Write([]byte(`{"data":{"aliyunId":"aliyun-1","email":"user@example.test"}}`))
		case r.URL.Path == "/data/v2/api.json":
			if r.Header.Get("Authorization") != "Bearer oauth-access" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"code":"200","data":{"cliAccessToken":"cs-token-1"}}`))
		case r.URL.Path == "/cli/api.json":
			if r.Header.Get("Authorization") != "Bearer cs-token-1" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = r.ParseForm()
			if r.Form.Get("region") != "ap-southeast-1" {
				http.Error(w, "bad region", http.StatusBadRequest)
				return
			}
			var params map[string]any
			_ = json.Unmarshal([]byte(r.Form.Get("params")), &params)
			api, _ := params["Api"].(string)
			switch api {
			case controlAPISubscription:
				_, _ = w.Write(csBusiness(map[string]any{
					"instanceCode":  "inst-1",
					"specCode":      "pro",
					"remainingDays": 20,
					"startTime":     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
					"endTime":       time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli(),
					"status":        "VALID",
				}))
			case controlAPIQuotaConfig:
				_, _ = w.Write(csBusiness(map[string]any{
					"pro": map[string]any{"five_hour": 100.0, "weekly": 1000.0, "monthly": 5000.0},
				}))
			case controlAPIUsage:
				_, _ = w.Write(csBusiness(map[string]any{
					"per5HourPercentage":  0.25,
					"per5HourResetTime":   resetMs,
					"per1WeekPercentage":  0.5,
					"per1WeekResetTime":   resetMs,
					"per1MonthPercentage": 0.1,
					"per1MonthResetTime":  resetMs,
				}))
			default:
				http.Error(w, "unknown api", http.StatusBadRequest)
			}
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

	init, err := client.StartDeviceFlow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if init.Token != "dev-token" || init.VerificationURL == "" || init.CodeVerifier == "" {
		t.Fatalf("init = %#v", init)
	}
	poll, err := client.PollDeviceFlow(context.Background(), init.ClientID, init.Token, init.CodeVerifier)
	if err != nil {
		t.Fatal(err)
	}
	if poll.Status != "complete" || poll.AccessToken != "oauth-access" || poll.User.Email != "user@example.test" {
		t.Fatalf("poll = %#v", poll)
	}
	info, err := client.GetAccountInfo(context.Background(), poll.AccessToken)
	if err != nil || info.Email != "user@example.test" || info.AliyunID != "aliyun-1" {
		t.Fatalf("info = %#v (%v)", info, err)
	}

	pq, err := client.FetchPersonalQuota(context.Background(), poll.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if !pq.Subscription.Active || pq.Subscription.SpecCode != "pro" || pq.Subscription.RemainingDays != 20 {
		t.Fatalf("subscription = %#v", pq.Subscription)
	}
	if pq.Limits.Monthly == nil || *pq.Limits.Monthly != 5000 || len(pq.Windows) != 3 {
		t.Fatalf("limits/windows = %#v / %#v", pq.Limits, pq.Windows)
	}

	// Quota provider uses the official endpoint when OAuth fields are present.
	now := time.Date(2026, 12, 23, 12, 34, 0, 0, time.UTC)
	cfg := mustConfig(t, "")
	qp := newQuotaProvider(cfg, func() time.Time { return now })
	qp.controlForRegion = func(string) *controlClient { return client }
	storage := testAuthStorage(t, "sk-sp-test-key-123456", map[string]any{
		"oauth_access_token": "oauth-access",
		"oauth_expires_at":   "2027-01-01T00:00:00Z",
	})
	resp, err := qp.FetchQuota(context.Background(), pluginapi.QuotaFetchRequest{AuthID: "auth-official", Provider: providerID, StorageJSON: storage})
	if err != nil {
		t.Fatal(err)
	}
	if violations := providerkit.CheckCard(resp); len(violations) > 0 {
		t.Fatalf("official card violations: %v", violations)
	}
	if resp.Subscription == nil || resp.Subscription.TierName != "Pro" || resp.Subscription.Plan != "Token Plan Personal" {
		t.Fatalf("subscription = %#v", resp.Subscription)
	}
	for _, window := range []string{"5h", "weekly", "monthly"} {
		if _, ok := findBucket(resp, window); !ok {
			t.Errorf("missing official bucket %q in %#v", window, resp.Groups)
		}
	}
	if b, _ := findBucket(resp, "5h"); b.RemainingFraction != 0.75 {
		t.Fatalf("5h bucket = %#v", b)
	}
	if len(resp.Summary) != 1 || resp.Summary[0].Key != "remaining_days" || resp.Summary[0].Value != 20 {
		t.Fatalf("summary = %#v", resp.Summary)
	}
}

func TestControlClientErrorsAreSafe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "SUPERSECRET upstream body", http.StatusUnauthorized)
	}))
	defer server.Close()
	client := newControlClient("ap-southeast-1")
	client.APIEndpoint = server.URL
	client.AuthEndpoint = server.URL
	client.CsDataEndpoint = server.URL
	client.HTTPClient = server.Client()

	_, err := client.StartDeviceFlow(context.Background())
	if err == nil || strings.Contains(err.Error(), "SUPERSECRET") {
		t.Fatalf("start error leaked body or succeeded: %v", err)
	}
	_, err = client.FetchPersonalQuota(context.Background(), "oauth")
	if err == nil || strings.Contains(err.Error(), "SUPERSECRET") {
		t.Fatalf("quota error leaked body or succeeded: %v", err)
	}
}
