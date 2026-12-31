package main

import (
	"bytes"
	"context"
	"crypto/hmac"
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
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	aliyunClientIDDomestic       = "4001958595402383681"
	aliyunClientIDInternational  = "4102369295402391842"
	aliyunOAuthScope             = "openid /internal/bailian/cli"
	aliyunOAuthRedirectURI       = "http://127.0.0.1:12345/oauth/callback"
	aliyunOAuthBaseDomestic      = "https://oauth.aliyun.com"
	aliyunOAuthBaseInternational = "https://oauth.alibabacloud.com"
	aliyunAuthURLDomestic        = "https://signin.aliyun.com/oauth2/v1/auth"
	aliyunAuthURLInternational   = "https://signin.alibabacloud.com/oauth2/v1/auth"
	aliyunCLIAccessTokenAction   = "GenerateCLIAccessToken"
	aliyunCLIAccessTokenVersion  = "2026-02-10"
	aliyunCLIAccessTokenPath     = "/modelstudio/cli/generateAccessToken"
	aliyunConsoleProduct         = "sfm_bailian"
	aliyunTokenPlanUsageAPI      = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/usage"
)

var aliyunQuotaFieldPattern = regexp.MustCompile(`^per(\d+)(Hour|Day|Week|Month)(Percentage|ResetTime)$`)

var errAliyunAuth = errors.New("alibaba cloud oauth authentication rejected")

type aliyunTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

type aliyunSTS struct {
	AccessKeyID     string
	AccessKeySecret string
	SecurityToken   string
	Expiration      time.Time
}

type aliyunClient struct {
	Site            string
	Region          string
	ClientID        string
	AuthURL         string
	OAuthBase       string
	ModelStudioBase string
	ConsoleBase     string
	ConsoleAction   string
	HTTPClient      *http.Client
	now             func() time.Time
}

func normalizeAliyunSite(site, region string) string {
	s := strings.ToLower(strings.TrimSpace(site))
	if s == "domestic" || s == "china" || s == "cn" {
		return "domestic"
	}
	if s == "international" || s == "intl" || s == "global" {
		return "international"
	}
	if strings.EqualFold(strings.TrimSpace(region), "ap-southeast-1") {
		return "international"
	}
	return "domestic"
}

func aliyunConsoleRegion(region, site string) string {
	r := strings.ToLower(strings.TrimSpace(region))
	if r == "cn-beijing" || r == "ap-southeast-1" {
		return r
	}
	if site == "international" {
		return "ap-southeast-1"
	}
	return "cn-beijing"
}

func newAliyunClient(site, region string) *aliyunClient {
	site = normalizeAliyunSite(site, region)
	region = aliyunConsoleRegion(region, site)
	c := &aliyunClient{
		Site:   site,
		Region: region,
		HTTPClient: &http.Client{
			Timeout: 25 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now: time.Now,
	}
	if site == "international" {
		c.ClientID = aliyunClientIDInternational
		c.AuthURL = aliyunAuthURLInternational
		c.OAuthBase = aliyunOAuthBaseInternational
	} else {
		c.ClientID = aliyunClientIDDomestic
		c.AuthURL = aliyunAuthURLDomestic
		c.OAuthBase = aliyunOAuthBaseDomestic
	}
	c.ModelStudioBase = "https://" + aliyunModelStudioHost(region)
	gatewayHost, action := aliyunConsoleGateway(region, site)
	c.ConsoleBase = "https://" + gatewayHost
	c.ConsoleAction = action
	return c
}

func aliyunModelStudioHost(region string) string {
	if region == "ap-southeast-1" {
		return "modelstudio.ap-southeast-1.aliyuncs.com"
	}
	return "modelstudio.cn-beijing.aliyuncs.com"
}

func aliyunConsoleGateway(region, site string) (host, action string) {
	switch region {
	case "ap-southeast-1":
		if site == "international" {
			return "bailian-singapore-cs.alibabacloud.com", "IntlBroadScopeAspnGateway"
		}
		return "modelstudio-cs.console.aliyun.com", "IntlBroadScopeAspnGateway"
	default:
		if site == "international" {
			return "bailian-cs.console.alibabacloud.com", "BroadScopeAspnGateway"
		}
		return "bailian-cs.console.aliyun.com", "BroadScopeAspnGateway"
	}
}

func (c *aliyunClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 25 * time.Second}
}

func (c *aliyunClient) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func randomURLToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (c *aliyunClient) StartAuth() (authURL, state, verifier string, err error) {
	if strings.TrimSpace(c.AuthURL) == "" || strings.TrimSpace(c.ClientID) == "" {
		return "", "", "", errors.New("alibaba cloud oauth client is not configured")
	}
	state = randomURLToken(32)
	verifier = randomURLToken(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	u, err := url.Parse(c.AuthURL)
	if err != nil {
		return "", "", "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.ClientID)
	q.Set("scope", aliyunOAuthScope)
	q.Set("redirect_uri", aliyunOAuthRedirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	u.RawQuery = q.Encode()
	return u.String(), state, verifier, nil
}

func parseAliyunCallback(callbackURL, expectedState string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(callbackURL))
	if err != nil || u == nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("invalid callback URL")
	}
	query := u.Query()
	states := query["state"]
	if len(states) != 1 || expectedState == "" || states[0] != expectedState {
		return "", errors.New("invalid OAuth state")
	}
	if query.Has("error") {
		return "", errors.New("OAuth authorization was denied or failed")
	}
	codes := query["code"]
	if len(codes) != 1 || strings.TrimSpace(codes[0]) == "" {
		return "", errors.New("missing or duplicate OAuth code")
	}
	return strings.TrimSpace(codes[0]), nil
}

func (c *aliyunClient) postOAuth(ctx context.Context, path string, headers http.Header, form url.Values) (map[string]any, error) {
	endpoint := strings.TrimRight(c.OAuthBase, "/") + path
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, err
	}
	for k, values := range headers {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("alibaba cloud oauth request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return nil, fmt.Errorf("alibaba cloud oauth response read failed")
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return nil, fmt.Errorf("alibaba cloud oauth response invalid (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("alibaba cloud oauth rejected (HTTP %d)", resp.StatusCode)
	}
	if errText, ok := data["error"].(string); ok && strings.TrimSpace(errText) != "" {
		return nil, errors.New("alibaba cloud oauth rejected")
	}
	if success, ok := data["Success"].(bool); ok && !success {
		return nil, errors.New("alibaba cloud oauth rejected")
	}
	return data, nil
}

func (c *aliyunClient) ExchangeCode(ctx context.Context, code, verifier string) (*aliyunTokens, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", c.ClientID)
	form.Set("code", code)
	form.Set("redirect_uri", aliyunOAuthRedirectURI)
	form.Set("code_verifier", verifier)
	h := http.Header{}
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	data, err := c.postOAuth(ctx, "/v1/token", h, form)
	if err != nil {
		return nil, err
	}
	return c.parseAliyunTokenResponse(data, "")
}

func (c *aliyunClient) RefreshTokens(ctx context.Context, refreshToken string) (*aliyunTokens, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return nil, errors.New("alibaba cloud oauth refresh token is missing")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", c.ClientID)
	form.Set("refresh_token", refreshToken)
	h := http.Header{}
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	data, err := c.postOAuth(ctx, "/v1/token", h, form)
	if err != nil {
		return nil, err
	}
	return c.parseAliyunTokenResponse(data, refreshToken)
}

func (c *aliyunClient) parseAliyunTokenResponse(data map[string]any, previousRefresh string) (*aliyunTokens, error) {
	accessToken, _ := data["access_token"].(string)
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, errors.New("alibaba cloud oauth token response is missing access_token")
	}
	refreshToken, _ := data["refresh_token"].(string)
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		refreshToken = previousRefresh
	}
	if refreshToken == "" {
		return nil, errors.New("alibaba cloud oauth token response is missing refresh_token")
	}
	if tokenType, ok := data["token_type"].(string); ok && tokenType != "" && !strings.EqualFold(tokenType, "Bearer") {
		return nil, errors.New("alibaba cloud oauth token type is invalid")
	}
	expiresIn, ok := numberToInt64(data["expires_in"])
	if !ok || expiresIn <= 0 {
		if f, okFloat := data["expires_in"].(string); okFloat {
			n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64)
			if err == nil && n > 0 {
				expiresIn = n
				ok = true
			}
		}
	}
	if !ok || expiresIn <= 0 {
		return nil, errors.New("alibaba cloud oauth token response is missing expires_in")
	}
	return &aliyunTokens{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    c.clock().Add(time.Duration(expiresIn) * time.Second).UTC(),
	}, nil
}

func (c *aliyunClient) ExchangeSTS(ctx context.Context, accessToken string) (*aliyunSTS, error) {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+accessToken)
	h.Set("Content-Type", "application/json")
	data, err := c.postOAuth(ctx, "/v1/exchange", h, nil)
	if err != nil {
		return nil, err
	}
	pick := func(keys ...string) string {
		for _, key := range keys {
			if s, ok := data[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	sts := &aliyunSTS{
		AccessKeyID:     pick("AccessKeyId", "accessKeyId"),
		AccessKeySecret: pick("AccessKeySecret", "accessKeySecret"),
		SecurityToken:   pick("SecurityToken", "securityToken"),
	}
	expiration := pick("Expiration", "expiration")
	if sts.AccessKeyID == "" || sts.AccessKeySecret == "" || sts.SecurityToken == "" || expiration == "" {
		return nil, errors.New("alibaba cloud oauth STS exchange returned incomplete credentials")
	}
	expiresAt, err := time.Parse(time.RFC3339, expiration)
	if err != nil || !expiresAt.After(c.clock()) {
		return nil, errors.New("alibaba cloud oauth STS exchange returned invalid expiration")
	}
	sts.Expiration = expiresAt.UTC()
	return sts, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hmacSHA256Hex(key, data string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

type acsSignConfig struct {
	AccessKeyID     string
	AccessKeySecret string
	SecurityToken   string
	Action          string
	Version         string
	Body            string
	Host            string
	Pathname        string
	Method          string
	QueryString     string
	Now             time.Time
}

func signACS3Request(cfg acsSignConfig) http.Header {
	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	if method == "" {
		method = http.MethodPost
	}
	now := cfg.Now
	if now.IsZero() {
		now = time.Now()
	}
	dateISO := now.UTC().Format("2006-01-02T15:04:05Z")
	nonce := newUUID()
	hashedBody := sha256Hex(cfg.Body)
	headers := map[string]string{
		"host":                  cfg.Host,
		"x-acs-action":          cfg.Action,
		"x-acs-version":         cfg.Version,
		"x-acs-date":            dateISO,
		"x-acs-signature-nonce": nonce,
		"x-acs-content-sha256":  hashedBody,
		"content-type":          "application/json",
	}
	if cfg.SecurityToken != "" {
		headers["x-acs-security-token"] = cfg.SecurityToken
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		if k == "host" || k == "content-type" || strings.HasPrefix(k, "x-acs-") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+":"+headers[k])
	}
	canonicalHeaders := strings.Join(lines, "\n") + "\n"
	signedHeaders := strings.Join(keys, ";")
	canonicalRequest := strings.Join([]string{method, cfg.Pathname, cfg.QueryString, canonicalHeaders, signedHeaders, hashedBody}, "\n")
	hashedCanonical := sha256Hex(canonicalRequest)
	stringToSign := "ACS3-HMAC-SHA256\n" + hashedCanonical
	signature := hmacSHA256Hex(cfg.AccessKeySecret, stringToSign)
	authorization := fmt.Sprintf("ACS3-HMAC-SHA256 Credential=%s,SignedHeaders=%s,Signature=%s", cfg.AccessKeyID, signedHeaders, signature)
	out := http.Header{}
	for k, v := range headers {
		if k == "host" {
			continue
		}
		out.Set(k, v)
	}
	out.Set("Authorization", authorization)
	return out
}

func (c *aliyunClient) GenerateCLIToken(ctx context.Context, sts *aliyunSTS) (string, error) {
	u, err := url.Parse(strings.TrimRight(c.ModelStudioBase, "/") + aliyunCLIAccessTokenPath)
	if err != nil || u == nil || u.Host == "" {
		return "", errors.New("invalid Alibaba Cloud OpenAPI endpoint")
	}
	headers := signACS3Request(acsSignConfig{
		AccessKeyID:     sts.AccessKeyID,
		AccessKeySecret: sts.AccessKeySecret,
		SecurityToken:   sts.SecurityToken,
		Action:          aliyunCLIAccessTokenAction,
		Version:         aliyunCLIAccessTokenVersion,
		Body:            "",
		Host:            u.Host,
		Pathname:        u.Path,
		Method:          http.MethodPost,
		Now:             c.clock(),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(nil))
	if err != nil {
		return "", err
	}
	for k, values := range headers {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("Alibaba Cloud CLI token exchange failed: %w", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return "", fmt.Errorf("Alibaba Cloud CLI token response read failed")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Alibaba Cloud CLI token exchange HTTP %d", resp.StatusCode)
	}
	var data map[string]any
	if err := json.Unmarshal(body, &data); err != nil || data == nil {
		return "", errors.New("Alibaba Cloud CLI token response invalid")
	}
	if success, ok := data["Success"].(bool); ok && !success {
		return "", errors.New("Alibaba Cloud CLI token exchange rejected")
	}
	if code, ok := data["Code"].(string); ok && strings.TrimSpace(code) != "" && !strings.EqualFold(code, "200") && !strings.EqualFold(code, "Success") {
		return "", errors.New("Alibaba Cloud CLI token exchange rejected")
	}
	token, _ := data["cliAccessToken"].(string)
	token = strings.TrimSpace(token)
	if token == "" {
		return "", errors.New("Alibaba Cloud CLI token response is missing cliAccessToken")
	}
	return token, nil
}

func (c *aliyunClient) FetchTokenPlanUsage(ctx context.Context, accessToken string) ([]usageWindow, error) {
	sts, err := c.ExchangeSTS(ctx, accessToken)
	if err != nil {
		return nil, err
	}
	cliToken, err := c.GenerateCLIToken(ctx, sts)
	if err != nil {
		return nil, err
	}
	return c.fetchTokenPlanUsageWithToken(ctx, cliToken)
}

func (c *aliyunClient) fetchTokenPlanUsageWithToken(ctx context.Context, cliToken string) ([]usageWindow, error) {
	gateway := strings.TrimRight(c.ConsoleBase, "/") + "/cli/api.json"
	u, err := url.Parse(gateway)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("action", c.ConsoleAction)
	q.Set("product", aliyunConsoleProduct)
	q.Set("api", aliyunTokenPlanUsageAPI)
	u.RawQuery = q.Encode()
	params, err := json.Marshal(map[string]any{
		"Api": aliyunTokenPlanUsageAPI,
		"V":   "1.0",
		"Data": map[string]any{
			"cornerstoneParam": map[string]any{
				"protocol":       "V2",
				"console":        "ONE_CONSOLE",
				"productCode":    "p_efm",
				"switchUserType": 3,
				"consoleSite":    "BAILIAN_ALIYUN",
			},
		},
	})
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("params", string(params))
	form.Set("region", c.Region)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+cliToken)
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("Alibaba Cloud Token Plan usage request failed: %w", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if readErr != nil {
		return nil, fmt.Errorf("Alibaba Cloud Token Plan usage response read failed")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: HTTP %d", errAliyunAuth, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Alibaba Cloud Token Plan usage HTTP %d", resp.StatusCode)
	}
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil || root == nil {
		return nil, errors.New("Alibaba Cloud Token Plan usage response invalid")
	}
	if err := checkAliyunGatewayFailure(root); err != nil {
		return nil, err
	}
	usage := extractAliyunUsageMap(root)
	if usage == nil {
		return nil, errors.New("Alibaba Cloud Token Plan usage payload missing")
	}
	windows := parseAliyunUsageWindows(usage)
	if len(windows) == 0 {
		return nil, errors.New("Alibaba Cloud Token Plan usage has no quota windows")
	}
	return windows, nil
}

func checkAliyunGatewayFailure(root map[string]any) error {
	if errText, ok := root["error"].(string); ok && strings.TrimSpace(errText) != "" {
		return errors.New("Alibaba Cloud console gateway rejected request")
	}
	data, _ := root["data"].(map[string]any)
	if data == nil {
		return nil
	}
	if success, ok := data["success"].(bool); ok && !success {
		if code, _ := data["errorCode"].(string); strings.Contains(strings.ToLower(code), "notlogined") || strings.Contains(strings.ToLower(code), "notauthorised") {
			return errAliyunAuth
		}
		return errors.New("Alibaba Cloud console gateway rejected request")
	}
	// Check known protocol layers for success=false without relying on the outer code type.
	for _, key := range []string{"DataV2", "data"} {
		layer, _ := data[key].(map[string]any)
		if layer == nil {
			continue
		}
		if success, ok := layer["success"].(bool); ok && !success {
			code, _ := layer["errorCode"].(string)
			if strings.Contains(strings.ToLower(code), "notlogined") {
				return errAliyunAuth
			}
			return errors.New("Alibaba Cloud console gateway rejected request")
		}
		if ret, ok := layer["ret"].([]any); ok {
			for _, item := range ret {
				if s, ok := item.(string); ok && s != "" && !strings.HasPrefix(s, "SUCCESS::") {
					return errors.New("Alibaba Cloud console gateway rejected request")
				}
			}
		}
		if inner, _ := layer["data"].(map[string]any); inner != nil {
			if success, ok := inner["success"].(bool); ok && !success {
				return errors.New("Alibaba Cloud console gateway rejected request")
			}
		}
	}
	return nil
}

func extractAliyunUsageMap(root map[string]any) map[string]any {
	data, _ := root["data"].(map[string]any)
	if data == nil {
		return nil
	}
	layer := data
	if dv2, ok := layer["DataV2"].(map[string]any); ok {
		layer = dv2
		if inner, ok := dv2["data"].(map[string]any); ok {
			layer = inner
		}
	}
	if inner, ok := layer["data"].(map[string]any); ok {
		if containsQuotaField(inner) || len(inner) > 0 {
			layer = inner
		}
	}
	if inner, ok := layer["data"].(map[string]any); ok && containsQuotaField(inner) {
		layer = inner
	}
	if containsQuotaField(layer) {
		return layer
	}
	// Fallback: search bounded known layers for per* quota fields.
	var walk func(v any, depth int) map[string]any
	walk = func(v any, depth int) map[string]any {
		if depth > 6 {
			return nil
		}
		m, ok := v.(map[string]any)
		if !ok || m == nil {
			return nil
		}
		if containsQuotaField(m) {
			return m
		}
		for _, key := range []string{"data", "DataV2"} {
			if child, ok := m[key]; ok {
				if found := walk(child, depth+1); found != nil {
					return found
				}
			}
		}
		return nil
	}
	return walk(root, 0)
}

func containsQuotaField(m map[string]any) bool {
	if m == nil {
		return false
	}
	for k := range m {
		if aliyunQuotaFieldPattern.MatchString(k) {
			return true
		}
	}
	return false
}

func parseAliyunUsageWindows(usage map[string]any) []usageWindow {
	type windowAgg struct {
		count int
		unit  string
		pct   *float64
		reset int64
	}
	aggs := map[string]*windowAgg{}
	for k, v := range usage {
		m := aliyunQuotaFieldPattern.FindStringSubmatch(k)
		if m == nil {
			continue
		}
		count, err := strconv.Atoi(m[1])
		if err != nil || count <= 0 {
			continue
		}
		key := m[1] + m[2]
		agg := aggs[key]
		if agg == nil {
			agg = &windowAgg{count: count, unit: m[2]}
			aggs[key] = agg
		}
		if m[3] == "Percentage" {
			if f, ok := numberToFloat64(v); ok {
				if f < 0 {
					f = 0
				}
				if f > 1 {
					f = 1
				}
				agg.pct = &f
			}
		} else if m[3] == "ResetTime" {
			if n, ok := numberToInt64(v); ok && n > 0 {
				agg.reset = n
			}
		}
	}
	out := make([]usageWindow, 0, len(aggs))
	for _, agg := range aggs {
		if agg.pct == nil {
			continue
		}
		hours := agg.count
		switch agg.unit {
		case "Day":
			hours *= 24
		case "Week":
			hours *= 24 * 7
		case "Month":
			hours *= 24 * 30
		}
		cycle := fmt.Sprintf("%d%s", agg.count, strings.ToLower(agg.unit))
		switch {
		case agg.count == 5 && agg.unit == "Hour":
			cycle = "5h"
		case agg.count == 1 && agg.unit == "Day":
			cycle = "daily"
		case agg.count == 1 && agg.unit == "Week":
			cycle = "weekly"
		case agg.count == 1 && agg.unit == "Month":
			cycle = "monthly"
		}
		out = append(out, usageWindow{
			Cycle:       cycle,
			Label:       cycle + " quota",
			UsedRatio:   *agg.pct,
			ResetTimeMs: agg.reset,
			hours:       hours,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].hours < out[j].hours })
	return out
}

func numberToFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func formatAliyunQuota(windows []usageWindow) pluginapi.QuotaFetchResponse {
	buckets := make([]pluginapi.QuotaBucket, 0, len(windows))
	for _, w := range windows {
		remaining := 1 - w.UsedRatio
		if remaining < 0 {
			remaining = 0
		}
		if remaining > 1 {
			remaining = 1
		}
		reset := ""
		if w.ResetTimeMs > 0 {
			reset = time.UnixMilli(w.ResetTimeMs).UTC().Format(time.RFC3339)
		}
		buckets = append(buckets, providerkit.NewQuotaBucket(w.Cycle, remaining, reset))
	}
	var groups []pluginapi.QuotaGroup
	if len(buckets) > 0 {
		groups = []pluginapi.QuotaGroup{{DisplayName: "Official Token Plan quota", Buckets: buckets}}
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: "Alibaba Cloud Token Plan"},
		Groups:       groups,
	}
}
