package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	controlAuthEndpoint   = "https://t.qwencloud.com"
	controlAPIEndpoint    = "https://cli.qwencloud.com"
	controlCsDataEndpoint = "https://ap-southeast-1-cs-data.qwencloud.com"
	controlUserAgent      = "qwencloud-cli/1.0.0"

	controlProductGateway  = "sfm_bailian"
	controlActionGateway   = "IntlBroadScopeAspnGateway"
	controlVersionGateway  = "1.0"
	controlProductRegional = "ModelStudioRegional"
	controlActionGenToken  = "GenerateCLIAccessToken"
	controlVersionGenToken = "2026-02-10"

	controlSoloCommodityCode = "sfm_tokenplansolo_public_intl"
	controlAPISubscription   = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/subscription"
	controlAPIQuotaConfig    = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/quota-config"
	controlAPIUsage          = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/usage"
	controlAPIModels         = "zeldaHttp.dashscopeModel./zelda/api/v1/modelCenter/listTokenPlanModels"

	controlCsTokenTTL = 20 * time.Minute
)

var errControlAuth = errors.New("qwencloud control authentication rejected")

type controlClient struct {
	AuthEndpoint   string
	APIEndpoint    string
	CsDataEndpoint string
	Region         string
	UserAgent      string
	HTTPClient     *http.Client

	mu      sync.Mutex
	csCache map[string]controlCsToken
	now     func() time.Time
}

type controlCsToken struct {
	token     string
	expiresAt time.Time
}

func newControlClient(region string) *controlClient {
	if strings.TrimSpace(region) == "" {
		region = defaultRegion
	}
	return &controlClient{
		AuthEndpoint:   controlAuthEndpoint,
		APIEndpoint:    controlAPIEndpoint,
		CsDataEndpoint: controlCsDataEndpoint,
		Region:         region,
		UserAgent:      controlUserAgent,
		HTTPClient: &http.Client{
			Timeout: 25 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		csCache: map[string]controlCsToken{},
		now:     time.Now,
	}
}

func (c *controlClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 25 * time.Second}
}

func (c *controlClient) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *controlClient) region() string {
	if r := strings.TrimSpace(c.Region); r != "" {
		return r
	}
	return defaultRegion
}

func (c *controlClient) userAgent() string {
	if ua := strings.TrimSpace(c.UserAgent); ua != "" {
		return ua
	}
	return controlUserAgent
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func newPKCE() (verifier, challenge string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

type controlDeviceCode struct {
	ClientID        string
	Token           string
	VerificationURL string
	ExpiresIn       int
	Interval        int
	CodeVerifier    string
}

type controlUser struct {
	ID       int64
	Email    string
	AliyunID string
}

type controlDevicePoll struct {
	Status       string
	AccessToken  string
	RefreshToken string
	ExpiresAt    string
	User         controlUser
}

func (c *controlClient) StartDeviceFlow(ctx context.Context) (*controlDeviceCode, error) {
	clientID := newUUID()
	verifier, challenge := newPKCE()
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	endpoint := strings.TrimRight(c.AuthEndpoint, "/") + "/cli/device/code?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("device flow start failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("device flow start read failed")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device flow start HTTP %d", resp.StatusCode)
	}
	var raw struct {
		Success bool `json:"Success"`
		Data    *struct {
			Token           string `json:"Token"`
			VerificationURL string `json:"VerificationUrl"`
			ExpiresIn       int    `json:"ExpiresIn"`
			Interval        int    `json:"Interval"`
		} `json:"Data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || !raw.Success || raw.Data == nil || strings.TrimSpace(raw.Data.Token) == "" || strings.TrimSpace(raw.Data.VerificationURL) == "" {
		return nil, fmt.Errorf("device flow start rejected")
	}
	interval := raw.Data.Interval
	if interval <= 0 {
		interval = 3
	}
	return &controlDeviceCode{
		ClientID:        clientID,
		Token:           raw.Data.Token,
		VerificationURL: raw.Data.VerificationURL,
		ExpiresIn:       raw.Data.ExpiresIn,
		Interval:        interval,
		CodeVerifier:    verifier,
	}, nil
}

func (c *controlClient) PollDeviceFlow(ctx context.Context, clientID, deviceToken, codeVerifier string) (*controlDevicePoll, error) {
	q := url.Values{}
	q.Set("client_id", clientID)
	q.Set("token", deviceToken)
	if codeVerifier != "" {
		q.Set("code_verifier", codeVerifier)
	}
	endpoint := strings.TrimRight(c.AuthEndpoint, "/") + "/cli/device/token?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("device flow poll failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("device flow poll read failed")
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.ToLower(string(body))
		switch {
		case strings.Contains(msg, "expired"):
			return &controlDevicePoll{Status: "expired_token"}, nil
		case strings.Contains(msg, "access_denied"):
			return &controlDevicePoll{Status: "access_denied"}, nil
		case strings.Contains(msg, "slow_down"):
			return &controlDevicePoll{Status: "slow_down"}, nil
		default:
			return nil, fmt.Errorf("device flow poll HTTP %d", resp.StatusCode)
		}
	}

	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("device flow poll response invalid")
	}
	data := mapValue(root, "Data")
	if data == nil {
		data = mapValue(root, "data")
	}
	status := strings.ToLower(strings.TrimSpace(firstString(data, "Status", "status")))
	if status == "" {
		status = strings.ToLower(strings.TrimSpace(firstString(root, "status", "Status")))
	}
	if status == "" {
		status = "authorization_pending"
	}
	if status != "complete" && status != "success" && status != "authorized" {
		return &controlDevicePoll{Status: status}, nil
	}

	creds := mapValue(data, "Credentials")
	if creds == nil {
		creds = mapValue(data, "credentials")
	}
	if creds == nil {
		creds = mapValue(root, "credentials")
	}
	if creds == nil {
		creds = mapValue(root, "Credentials")
	}
	out := &controlDevicePoll{Status: "complete"}
	if creds != nil {
		out.AccessToken = firstString(creds, "AccessToken", "access_token")
		out.RefreshToken = firstString(creds, "RefreshToken", "refresh_token")
		out.ExpiresAt = firstString(creds, "ExpireTime", "expire_time", "ExpiresAt", "expires_at")
		u := mapValue(creds, "User")
		if u == nil {
			u = mapValue(creds, "user")
		}
		if u != nil {
			if n, ok := numberToInt64(u["Id"]); ok {
				out.User.ID = n
			} else if n, ok := numberToInt64(u["id"]); ok {
				out.User.ID = n
			}
			out.User.Email = firstString(u, "Email", "email")
			out.User.AliyunID = firstString(u, "AliyunId", "aliyunId", "AliyunID", "aliyun_id", "Organization", "organization")
		}
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return nil, fmt.Errorf("device flow completed without an access token")
	}
	return out, nil
}

func (c *controlClient) GetAccountInfo(ctx context.Context, accessToken string) (controlUser, error) {
	endpoint := strings.TrimRight(c.APIEndpoint, "/") + "/api/account/info.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return controlUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := c.client().Do(req)
	if err != nil {
		return controlUser{}, fmt.Errorf("account info failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return controlUser{}, fmt.Errorf("account info read failed")
	}
	if resp.StatusCode != http.StatusOK {
		return controlUser{}, fmt.Errorf("account info HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			AliyunID string `json:"aliyunId"`
			Email    string `json:"email"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return controlUser{}, fmt.Errorf("account info response invalid")
	}
	return controlUser{AliyunID: out.Data.AliyunID, Email: out.Data.Email}, nil
}

func (c *controlClient) generateCLIToken(ctx context.Context, oauthToken string) (string, error) {
	endpoint := strings.TrimRight(c.APIEndpoint, "/") + "/data/v2/api.json"
	payload := map[string]any{
		"product": controlProductRegional,
		"action":  controlActionGenToken,
		"version": controlVersionGenToken,
		"region":  c.region(),
		"params":  map[string]any{},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+oauthToken)
	req.Header.Set("User-Agent", c.userAgent())
	resp, err := c.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("control token exchange failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("%w: HTTP %d", errControlAuth, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("control token exchange HTTP %d", resp.StatusCode)
	}
	var env struct {
		Code string `json:"code"`
		Data struct {
			Token string `json:"cliAccessToken"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&env); err != nil {
		return "", fmt.Errorf("control token exchange response invalid")
	}
	if env.Code != "200" || strings.TrimSpace(env.Data.Token) == "" || env.Data.Token == oauthToken {
		return "", fmt.Errorf("control token exchange rejected")
	}
	return env.Data.Token, nil
}

func controlCsCacheKey(oauthToken string) string {
	sum := sha256.Sum256([]byte(oauthToken))
	return hex.EncodeToString(sum[:8])
}

func (c *controlClient) acquireCsToken(ctx context.Context, oauthToken string, force bool) (string, error) {
	key := controlCsCacheKey(oauthToken)
	if !force {
		c.mu.Lock()
		cached, ok := c.csCache[key]
		c.mu.Unlock()
		if ok && c.clock().Before(cached.expiresAt) {
			return cached.token, nil
		}
	}
	token, err := c.generateCLIToken(ctx, oauthToken)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.csCache[key] = controlCsToken{token: token, expiresAt: c.clock().Add(controlCsTokenTTL)}
	c.mu.Unlock()
	return token, nil
}

func (c *controlClient) invalidateCsToken(oauthToken string) {
	c.mu.Lock()
	delete(c.csCache, controlCsCacheKey(oauthToken))
	c.mu.Unlock()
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

func (c *controlClient) callCsDataRaw(ctx context.Context, api string, data map[string]any, bearer, expectedCode string) ([]byte, error) {
	region := c.region()
	payloadData := make(map[string]any, len(data)+1)
	for k, v := range data {
		payloadData[k] = v
	}
	payloadData["cornerstoneParam"] = map[string]any{
		"protocol":       "V2",
		"console":        "ONE_CONSOLE",
		"xsp_lang":       "en-US",
		"productCode":    "p_efm",
		"switchUserType": 3,
		"consoleSite":    consoleSiteForRegion(region),
	}
	params, err := json.Marshal(map[string]any{
		"Api":  api,
		"V":    controlVersionGateway,
		"Data": payloadData,
	})
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimRight(c.CsDataEndpoint, "/") + "/cli/api.json")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("action", controlActionGateway)
	q.Set("product", controlProductGateway)
	q.Set("api", api)
	u.RawQuery = q.Encode()
	form := url.Values{}
	form.Set("params", string(params))
	form.Set("region", region)
	bodyForm := form.Encode()

	doOnce := func() ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(bodyForm))
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", c.userAgent())
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := c.client().Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return body, resp.StatusCode, readErr
	}

	body, status, err := doOnce()
	if err != nil || (status >= 300 && status < 400) {
		body, status, err = doOnce()
	}
	if err != nil {
		return nil, fmt.Errorf("cs-data request failed: %w", err)
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, fmt.Errorf("%w: HTTP %d", errControlAuth, status)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("cs-data HTTP %d", status)
	}

	var outer struct {
		Code            string `json:"code"`
		SuccessResponse bool   `json:"successResponse"`
		Data            struct {
			Success   bool   `json:"success"`
			ErrorCode string `json:"errorCode"`
			DataV2    struct {
				Ret  []string        `json:"ret"`
				Data json.RawMessage `json:"data"`
			} `json:"DataV2"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &outer); err != nil {
		return nil, fmt.Errorf("cs-data response invalid")
	}
	if outer.Code != "200" || !outer.SuccessResponse {
		return nil, fmt.Errorf("cs-data gateway rejected request")
	}
	if !outer.Data.Success && outer.Data.ErrorCode == "BailianGateway.Login.NotLogined" {
		return nil, errControlAuth
	}
	if !outer.Data.Success || outer.Data.ErrorCode != "" {
		return nil, fmt.Errorf("cs-data gateway error")
	}
	if len(outer.Data.DataV2.Ret) == 0 || !strings.HasPrefix(outer.Data.DataV2.Ret[0], "SUCCESS::") {
		return nil, fmt.Errorf("cs-data request failed")
	}

	var business struct {
		Code    json.RawMessage `json:"code"`
		Success bool            `json:"success"`
	}
	if err := json.Unmarshal(outer.Data.DataV2.Data, &business); err != nil {
		return nil, fmt.Errorf("cs-data business response invalid")
	}
	codeStr := strings.Trim(string(business.Code), `"`)
	if !business.Success || expectedCode != "" && codeStr != expectedCode {
		return nil, fmt.Errorf("cs-data business rejected request")
	}
	return outer.Data.DataV2.Data, nil
}

func (c *controlClient) callCsDataAuthed(ctx context.Context, oauthToken, api string, data map[string]any, expectedCode string) ([]byte, error) {
	if strings.TrimSpace(oauthToken) == "" {
		return nil, errControlAuth
	}
	csToken, err := c.acquireCsToken(ctx, oauthToken, false)
	if err != nil {
		return nil, err
	}
	raw, err := c.callCsDataRaw(ctx, api, data, csToken, expectedCode)
	if errors.Is(err, errControlAuth) {
		c.invalidateCsToken(oauthToken)
		csToken, err = c.acquireCsToken(ctx, oauthToken, true)
		if err != nil {
			return nil, err
		}
		return c.callCsDataRaw(ctx, api, data, csToken, expectedCode)
	}
	return raw, err
}

type personalQuota struct {
	Subscription personalSubscription
	Limits       tierQuotaLimits
	Windows      []usageWindow
}

type personalSubscription struct {
	Active        bool
	InstanceCode  string
	SpecCode      string
	RemainingDays int
	StartTimeMs   int64
	EndTimeMs     int64
	AutoRenew     bool
}

type tierQuotaLimits struct {
	FiveHour *float64
	Weekly   *float64
	Monthly  *float64
}

type usageWindow struct {
	Cycle       string
	Label       string
	UsedRatio   float64
	ResetTimeMs int64
}

func (c *controlClient) FetchPersonalQuota(ctx context.Context, oauthToken string) (*personalQuota, error) {
	subscriptionRaw, err := c.callCsDataAuthed(ctx, oauthToken, controlAPISubscription, map[string]any{
		"commodityCode": controlSoloCommodityCode,
	}, "SUCCESS")
	if err != nil {
		return nil, err
	}
	var sub struct {
		Data *struct {
			InstanceCode  string `json:"instanceCode"`
			SpecCode      string `json:"specCode"`
			RemainingDays int    `json:"remainingDays"`
			StartTime     int64  `json:"startTime"`
			EndTime       int64  `json:"endTime"`
			AutoRenewFlag bool   `json:"autoRenewFlag"`
			Status        string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(subscriptionRaw, &sub); err != nil {
		return nil, fmt.Errorf("subscription response invalid")
	}
	out := &personalQuota{}
	if sub.Data == nil || !strings.EqualFold(strings.TrimSpace(sub.Data.Status), "VALID") {
		return out, nil
	}
	out.Subscription = personalSubscription{
		Active:        true,
		InstanceCode:  sub.Data.InstanceCode,
		SpecCode:      sub.Data.SpecCode,
		RemainingDays: sub.Data.RemainingDays,
		StartTimeMs:   sub.Data.StartTime,
		EndTimeMs:     sub.Data.EndTime,
		AutoRenew:     sub.Data.AutoRenewFlag,
	}

	var wg sync.WaitGroup
	var limits tierQuotaLimits
	var windows []usageWindow
	var usageErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		raw, err := c.callCsDataAuthed(ctx, oauthToken, controlAPIQuotaConfig, map[string]any{}, "SUCCESS")
		if err != nil {
			raw, err = c.callCsDataRaw(ctx, controlAPIQuotaConfig, map[string]any{}, "", "SUCCESS")
			if err != nil {
				return
			}
		}
		var cfg struct {
			Data map[string]struct {
				FiveHour *float64 `json:"five_hour"`
				Weekly   *float64 `json:"weekly"`
				Monthly  *float64 `json:"monthly"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &cfg) == nil {
			if t, ok := cfg.Data[sub.Data.SpecCode]; ok {
				limits = tierQuotaLimits{FiveHour: t.FiveHour, Weekly: t.Weekly, Monthly: t.Monthly}
			}
		}
	}()
	go func() {
		defer wg.Done()
		raw, err := c.callCsDataAuthed(ctx, oauthToken, controlAPIUsage, map[string]any{}, "SUCCESS")
		if err != nil {
			usageErr = err
			return
		}
		windows, usageErr = parseSoloUsage(raw)
	}()
	wg.Wait()
	if usageErr != nil {
		return nil, usageErr
	}
	out.Limits = limits
	out.Windows = windows
	return out, nil
}

func parseSoloUsage(raw []byte) ([]usageWindow, error) {
	var env struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("usage response invalid")
	}
	if len(env.Data) == 0 {
		return nil, nil
	}
	defs := []struct {
		cycle string
		label string
		pct   string
		reset string
	}{
		{"five_hour", "5-Hour Quota", "per5HourPercentage", "per5HourResetTime"},
		{"weekly", "Weekly Quota", "per1WeekPercentage", "per1WeekResetTime"},
		{"monthly", "Monthly Quota", "per1MonthPercentage", "per1MonthResetTime"},
	}
	var out []usageWindow
	for _, d := range defs {
		rawPct, ok := env.Data[d.pct]
		if !ok || strings.TrimSpace(string(rawPct)) == "null" {
			continue
		}
		var ratio float64
		if err := json.Unmarshal(rawPct, &ratio); err != nil {
			continue
		}
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		var resetMs int64
		if rawReset, ok := env.Data[d.reset]; ok && strings.TrimSpace(string(rawReset)) != "null" {
			_ = json.Unmarshal(rawReset, &resetMs)
		}
		out = append(out, usageWindow{
			Cycle:       d.cycle,
			Label:       d.label,
			UsedRatio:   ratio,
			ResetTimeMs: resetMs,
		})
	}
	return out, nil
}

func mapValue(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if m == nil {
			return ""
		}
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func tierDisplayName(spec string) string {
	switch strings.ToLower(strings.TrimSpace(spec)) {
	case "lite":
		return "Lite"
	case "essential":
		return "Essential"
	case "standard":
		return "Standard"
	case "pro":
		return "Pro"
	default:
		if spec == "" {
			return "Personal"
		}
		return strings.ToUpper(spec[:1]) + spec[1:]
	}
}
