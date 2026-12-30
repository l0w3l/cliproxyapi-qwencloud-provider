package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed login.html
var loginPageHTML string

//go:embed logo.svg
var logoAsset []byte

const (
	loginSessionTTL      = 10 * time.Minute
	saveManagementPath   = "/qwen-alibaba/save"
	oauthStartPath       = "/qwen-alibaba/oauth/start"
	oauthPollPath        = "/qwen-alibaba/oauth/poll"
	aliyunStartPath      = "/qwen-alibaba/oauth/alibaba/start"
	aliyunCompletePath   = "/qwen-alibaba/oauth/alibaba/complete"
	loginResourcePath    = "/login"
	logoResourcePath     = "/logo.svg"
	defaultResourceBase  = "/v0/resource/plugins/qwen-alibaba"
	loginPageContentType = "text/html; charset=utf-8"
)

type loginSession struct {
	mu        sync.Mutex
	state     string
	createdAt time.Time
	expiresAt time.Time

	// Optional account OAuth for official Token Plan limits (QwenCloud device flow or Alibaba Cloud PKCE).
	clientID       string
	deviceToken    string
	codeVerifier   string
	aliyunState    string
	aliyunVerifier string
	oauthProvider  string
	oauthSite      string
	oauthRegion    string
	oauthToken     string
	oauthRefresh   string
	oauthExpires   string
	oauthUser      controlUser
	oauthComplete  bool

	done     bool
	authData pluginapi.AuthData
	errMsg   string
}

func loginRandomState() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *authProvider) RegisterManagement(_ context.Context, req pluginapi.ManagementRegistrationRequest) (pluginapi.ManagementRegistrationResponse, error) {
	if a == nil {
		return pluginapi.ManagementRegistrationResponse{}, errors.New("auth provider is unavailable")
	}
	return pluginapi.ManagementRegistrationResponse{
		Resources: []pluginapi.ResourceRoute{
			{
				Path:        logoResourcePath,
				Description: "Qwen/Alibaba Cloud logo",
				Handler:     a,
			},
			{
				Path:        loginResourcePath,
				Menu:        "QwenCloud login",
				Description: "Connect a Qwen/Alibaba Cloud API key",
				Handler:     a,
			},
		},
		Routes: []pluginapi.ManagementRoute{
			{
				Method:      http.MethodPost,
				Path:        saveManagementPath,
				Description: "Save a QwenCloud / Alibaba Cloud API key login",
				Handler:     a,
			},
			{
				Method:      http.MethodPost,
				Path:        oauthStartPath,
				Description: "Start QwenCloud account OAuth for official Token Plan limits",
				Handler:     a,
			},
			{
				Method:      http.MethodPost,
				Path:        oauthPollPath,
				Description: "Poll QwenCloud account OAuth for official Token Plan limits",
				Handler:     a,
			},
			{
				Method:      http.MethodPost,
				Path:        aliyunStartPath,
				Description: "Start Alibaba Cloud OAuth for official Token Plan limits",
				Handler:     a,
			},
			{
				Method:      http.MethodPost,
				Path:        aliyunCompletePath,
				Description: "Complete Alibaba Cloud OAuth with the callback URL",
				Handler:     a,
			},
		},
	}, nil
}

func (a *authProvider) StartLogin(_ context.Context, _ pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	if a == nil || a.cfg == nil || !a.cfg.Enabled {
		return pluginapi.AuthLoginStartResponse{}, providerDisabledError()
	}
	a.sweepLoginSessions()
	now := time.Now()
	sess := &loginSession{
		state:     loginRandomState(),
		createdAt: now,
		expiresAt: now.Add(loginSessionTTL),
	}
	base := defaultResourceBase
	if a.resourceBasePath != nil {
		if value := strings.TrimRight(strings.TrimSpace(a.resourceBasePath()), "/"); value != "" {
			base = value
		}
	}
	a.mu.Lock()
	a.logins[sess.state] = sess
	a.mu.Unlock()
	time.AfterFunc(loginSessionTTL, func() {
		a.removeLoginSession(sess.state)
	})
	loginURL := base + loginResourcePath + "?state=" + url.QueryEscape(sess.state)
	return pluginapi.AuthLoginStartResponse{
		Provider:  providerID,
		URL:       loginURL,
		State:     sess.state,
		ExpiresAt: sess.expiresAt,
	}, nil
}

func (a *authProvider) PollLogin(_ context.Context, req pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	state := strings.TrimSpace(req.State)
	a.mu.Lock()
	sess := a.logins[state]
	a.mu.Unlock()
	if sess == nil {
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusError,
			Message: "Login session expired. Please start login again.",
		}, nil
	}
	if time.Now().After(sess.expiresAt) {
		a.removeLoginSession(state)
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusError,
			Message: "Login session timed out. Please try again.",
		}, nil
	}
	sess.mu.Lock()
	done := sess.done
	authData := sess.authData
	errMsg := sess.errMsg
	sess.mu.Unlock()
	if errMsg != "" {
		a.removeLoginSession(state)
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusError,
			Message: errMsg,
		}, nil
	}
	if !done {
		return pluginapi.AuthLoginPollResponse{
			Status:  pluginapi.AuthLoginStatusPending,
			Message: "Waiting for API key submission in the login page",
		}, nil
	}
	time.AfterFunc(2*time.Second, func() {
		a.removeLoginSession(state)
	})
	return pluginapi.AuthLoginPollResponse{
		Status: pluginapi.AuthLoginStatusSuccess,
		Auth:   authData,
	}, nil
}

func (a *authProvider) HandleManagement(_ context.Context, req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	path := strings.TrimRight(strings.TrimSpace(req.Path), "/")
	switch {
	case method == http.MethodGet && strings.HasSuffix(path, logoResourcePath):
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusOK,
			Headers: http.Header{
				"Content-Type":  []string{"image/svg+xml; charset=utf-8"},
				"Cache-Control": []string{"public, max-age=86400"},
			},
			Body: logoAsset,
		}, nil
	case method == http.MethodGet && strings.HasSuffix(path, loginResourcePath):
		return a.handleLoginPage(req), nil
	case method == http.MethodPost && (strings.HasSuffix(path, saveManagementPath) || strings.HasSuffix(path, "/save")):
		return a.handleSaveLogin(req), nil
	case method == http.MethodPost && strings.HasSuffix(path, oauthStartPath):
		return a.handleOAuthStart(req), nil
	case method == http.MethodPost && strings.HasSuffix(path, oauthPollPath):
		return a.handleOAuthPoll(req), nil
	case method == http.MethodPost && strings.HasSuffix(path, aliyunStartPath):
		return a.handleAliyunStart(req), nil
	case method == http.MethodPost && strings.HasSuffix(path, aliyunCompletePath):
		return a.handleAliyunComplete(req), nil
	default:
		return managementJSON(http.StatusNotFound, map[string]string{"error": "route not found"}), nil
	}
}

func (a *authProvider) handleLoginPage(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	state := strings.TrimSpace(req.Query.Get("state"))
	if a.getSession(state) == nil {
		return pluginapi.ManagementResponse{
			StatusCode: http.StatusBadRequest,
			Headers:    http.Header{"Content-Type": []string{"text/plain; charset=utf-8"}},
			Body:       []byte("Login session expired. Start login again from CLIProxyAPI."),
		}
	}
	page := strings.ReplaceAll(loginPageHTML, "__DEFAULT_REGION__", a.cfg.Region)
	return pluginapi.ManagementResponse{
		StatusCode: http.StatusOK,
		Headers: http.Header{
			"Content-Type":           []string{loginPageContentType},
			"Cache-Control":          []string{"no-store"},
			"X-Content-Type-Options": []string{"nosniff"},
			"X-Frame-Options":        []string{"DENY"},
		},
		Body: []byte(page),
	}
}

type loginSaveInput struct {
	State    string `json:"state"`
	APIKey   string `json:"api_key"`
	Label    string `json:"label"`
	Region   string `json:"region"`
	Edition  string `json:"edition"`
	BaseURL  string `json:"base_url"`
	PlanType string `json:"plan_type"`
	Prefix   string `json:"prefix"`
	ProxyURL string `json:"proxy_url"`
	Weight   *int64 `json:"weight"`
	Priority *int64 `json:"priority"`
}

func (a *authProvider) handleSaveLogin(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	if len(req.Body) > 64<<10 {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "request body is too large"})
	}
	var in loginSaveInput
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	if strings.TrimSpace(in.State) == "" {
		in.State = strings.TrimSpace(req.Query.Get("state"))
	}
	state := strings.TrimSpace(in.State)
	sess := a.getSession(state)
	if sess == nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Login session expired. Start login again."})
	}
	if time.Now().After(sess.expiresAt) {
		a.removeLoginSession(state)
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Login session timed out. Start login again."})
	}

	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" || len(apiKey) > 4096 || apiKeyBadChar.MatchString(apiKey) {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid API key"})
	}
	if !strings.HasPrefix(apiKey, "sk-") || len(apiKey) < 12 {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "API key must start with sk-sp- (Token Plan) or sk- (PAYG)"})
	}
	region := strings.ToLower(strings.TrimSpace(in.Region))
	if region == "" {
		region = a.cfg.Region
	}
	if !regionPattern.MatchString(region) {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid region"})
	}
	edition := "PERSONAL"
	switch strings.ToLower(strings.TrimSpace(in.Edition)) {
	case "", "personal", "individual":
		edition = "PERSONAL"
	case "team":
		edition = "TEAM"
	default:
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid edition"})
	}
	customBase := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if customBase != "" {
		if err := validateEndpointURL(customBase, false, false); err != nil {
			return managementJSON(http.StatusBadRequest, map[string]string{"error": "custom base URL must use https:// (or localhost HTTP)"})
		}
	}
	planChoice := strings.ToLower(strings.TrimSpace(in.PlanType))
	if planChoice == "" {
		planChoice = "auto"
	}
	// Final synchronous OAuth poll when the user saves right after approving in another tab.
	oauthStatus := "not_started"
	sess.mu.Lock()
	hasOAuthFlow := sess.deviceToken != "" && !sess.oauthComplete
	alreadyComplete := sess.oauthComplete
	sess.mu.Unlock()
	if alreadyComplete {
		oauthStatus = "complete"
	} else if hasOAuthFlow {
		pollCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		st, _, pollErr := a.pollOAuthOnce(pollCtx, sess)
		cancel()
		if pollErr != nil {
			oauthStatus = "error"
		} else if st != "" {
			oauthStatus = st
		}
	}
	if oauthStatus == "authorization_pending" || oauthStatus == "slow_down" {
		return managementJSON(http.StatusConflict, map[string]string{"error": "QwenCloud account login is still pending. Approve it in the opened tab, then save again."})
	}
	fields := map[string]any{
		"type":      providerID,
		"auth_kind": "apikey",
		"api_key":   apiKey,
		"region":    region,
		"edition":   edition,
	}
	if label := strings.TrimSpace(in.Label); label != "" {
		fields["label"] = label
	}
	if customBase != "" {
		fields["base_url"] = customBase
	}
	if prefix := strings.TrimSpace(in.Prefix); prefix != "" {
		fields["prefix"] = prefix
	}
	if proxyURL := strings.TrimSpace(in.ProxyURL); proxyURL != "" {
		fields["proxy_url"] = proxyURL
	}
	if in.Weight != nil {
		fields["weight"] = *in.Weight
	}
	if in.Priority != nil {
		fields["priority"] = *in.Priority
	}
	sess.mu.Lock()
	if sess.oauthToken != "" {
		fields["auth_kind"] = "oauth"
		fields["oauth_access_token"] = sess.oauthToken
		fields["oauth_refresh_token"] = sess.oauthRefresh
		fields["oauth_expires_at"] = sess.oauthExpires
		fields["oauth_client_id"] = sess.clientID
		provider := sess.oauthProvider
		if provider == "" {
			provider = "qwencloud"
		}
		fields["oauth_provider"] = provider
		fields["oauth_site"] = normalizeAliyunSite(sess.oauthSite, sess.oauthRegion)
	}
	if sess.oauthUser.Email != "" {
		fields["email"] = sess.oauthUser.Email
	}
	if sess.oauthUser.AliyunID != "" {
		fields["aliyun_id"] = sess.oauthUser.AliyunID
	}
	sess.mu.Unlock()
	switch planChoice {
	case "auto", "":
		if strings.HasPrefix(apiKey, "sk-sp-") {
			fields["plan_type"] = string(planTokenPlan)
		} else {
			fields["plan_type"] = string(planPayg)
		}
	case "token_plan", "token-plan", "tokenplan":
		fields["plan_type"] = string(planTokenPlan)
	case "payg", "pay-as-you-go", "pay_as_you_go":
		fields["plan_type"] = string(planPayg)
	default:
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "plan_type must be auto, token_plan or payg"})
	}

	rawFields, err := json.Marshal(fields)
	if err != nil {
		return managementJSON(http.StatusInternalServerError, map[string]string{"error": "cannot encode credential"})
	}
	ac, err := parseAuthConfig(a.cfg, rawFields, nil)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": publicErrorMessage(err)})
	}
	fileName := fmt.Sprintf("%s-%s.json", providerID, keyShortHash(apiKey))
	authData, err := authDataFromFields(a.cfg, fields, fileName, fileName, rawFields)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": publicErrorMessage(err)})
	}
	sess.mu.Lock()
	sess.authData = authData
	sess.done = true
	sess.errMsg = ""
	sess.mu.Unlock()
	return managementJSON(http.StatusOK, map[string]any{
		"ok":              true,
		"id":              authData.ID,
		"label":           authData.Label,
		"plan_type":       string(ac.Plan),
		"base_url":        ac.BaseURL,
		"oauth_connected": ac.OAuthAccessToken != "",
		"oauth_status":    oauthStatus,
	})
}

func (a *authProvider) controlClient(region string) *controlClient {
	if a.controlForRegion != nil {
		return a.controlForRegion(region)
	}
	return newControlClient(region)
}

func (a *authProvider) aliyunClient(site, region string) *aliyunClient {
	if a.aliyunClientFor != nil {
		return a.aliyunClientFor(site, region)
	}
	return newAliyunClient(site, region)
}

type loginStateRequest struct {
	State  string `json:"state"`
	Region string `json:"region"`
}

func (a *authProvider) resolveRequestSession(body []byte, queryState string) (*loginSession, loginStateRequest, pluginapi.ManagementResponse, bool) {
	var in loginStateRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &in); err != nil {
			return nil, in, managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid request"}), false
		}
	}
	if strings.TrimSpace(in.State) == "" {
		in.State = strings.TrimSpace(queryState)
	}
	state := strings.TrimSpace(in.State)
	sess := a.getSession(state)
	if sess == nil {
		return nil, in, managementJSON(http.StatusBadRequest, map[string]string{"error": "Login session expired. Start login again."}), false
	}
	if time.Now().After(sess.expiresAt) {
		a.removeLoginSession(state)
		return nil, in, managementJSON(http.StatusBadRequest, map[string]string{"error": "Login session timed out. Start login again."}), false
	}
	region := strings.ToLower(strings.TrimSpace(in.Region))
	if region == "" {
		region = a.cfg.Region
	}
	if !regionPattern.MatchString(region) {
		return nil, in, managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid region"}), false
	}
	in.Region = region
	return sess, in, pluginapi.ManagementResponse{}, true
}

func (a *authProvider) handleOAuthStart(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	sess, in, errResp, ok := a.resolveRequestSession(req.Body, req.Query.Get("state"))
	if !ok {
		return errResp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	init, err := a.controlClient(in.Region).StartDeviceFlow(ctx)
	if err != nil {
		return managementJSON(http.StatusBadGateway, map[string]string{"error": "Could not start QwenCloud account login. Try again."})
	}
	sess.mu.Lock()
	sess.clientID = init.ClientID
	sess.deviceToken = init.Token
	sess.codeVerifier = init.CodeVerifier
	sess.aliyunState = ""
	sess.aliyunVerifier = ""
	sess.oauthProvider = "qwencloud"
	sess.oauthSite = "international"
	sess.oauthRegion = in.Region
	sess.oauthComplete = false
	sess.oauthToken = ""
	sess.oauthRefresh = ""
	sess.oauthExpires = ""
	sess.oauthUser = controlUser{}
	sess.mu.Unlock()
	return managementJSON(http.StatusOK, map[string]any{
		"verification_url": init.VerificationURL,
		"expires_in":       init.ExpiresIn,
		"interval":         init.Interval,
	})
}

func (a *authProvider) pollOAuthOnce(ctx context.Context, sess *loginSession) (string, controlUser, error) {
	sess.mu.Lock()
	if sess.oauthComplete {
		user := sess.oauthUser
		sess.mu.Unlock()
		return "complete", user, nil
	}
	clientID, token, verifier, region := sess.clientID, sess.deviceToken, sess.codeVerifier, sess.oauthRegion
	sess.mu.Unlock()
	if clientID == "" || token == "" {
		return "not_started", controlUser{}, nil
	}
	client := a.controlClient(region)
	poll, err := client.PollDeviceFlow(ctx, clientID, token, verifier)
	if err != nil {
		return "", controlUser{}, err
	}
	if poll.Status != "complete" || poll.AccessToken == "" {
		return poll.Status, controlUser{}, nil
	}
	user := poll.User
	if user.Email == "" && user.AliyunID == "" {
		if info, infoErr := client.GetAccountInfo(ctx, poll.AccessToken); infoErr == nil {
			user = info
		}
	}
	sess.mu.Lock()
	sess.oauthToken = poll.AccessToken
	sess.oauthRefresh = poll.RefreshToken
	sess.oauthExpires = poll.ExpiresAt
	sess.oauthUser = user
	sess.oauthComplete = true
	sess.mu.Unlock()
	return "complete", user, nil
}

func (a *authProvider) handleOAuthPoll(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	sess, _, errResp, ok := a.resolveRequestSession(req.Body, req.Query.Get("state"))
	if !ok {
		return errResp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	status, user, err := a.pollOAuthOnce(ctx, sess)
	if err != nil {
		return managementJSON(http.StatusBadGateway, map[string]string{"error": "QwenCloud account login poll failed. Try again."})
	}
	if status == "not_started" {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "QwenCloud account login not started"})
	}
	if status == "complete" {
		return managementJSON(http.StatusOK, map[string]any{
			"status": "complete",
			"user": map[string]any{
				"email":     user.Email,
				"aliyun_id": user.AliyunID,
			},
		})
	}
	return managementJSON(http.StatusOK, map[string]any{"status": status})
}

type aliyunStartInput struct {
	State  string `json:"state"`
	Region string `json:"region"`
	Site   string `json:"site"`
}

type aliyunCompleteInput struct {
	State       string `json:"state"`
	Region      string `json:"region"`
	Site        string `json:"site"`
	CallbackURL string `json:"callback_url"`
}

func (a *authProvider) handleAliyunStart(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	sess, base, errResp, ok := a.resolveRequestSession(req.Body, req.Query.Get("state"))
	if !ok {
		return errResp
	}
	var in aliyunStartInput
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &in); err != nil {
			return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
		}
	}
	site := normalizeAliyunSite(in.Site, base.Region)
	region := aliyunConsoleRegion(base.Region, site)
	client := a.aliyunClient(site, region)
	authURL, state, verifier, err := client.StartAuth()
	if err != nil {
		return managementJSON(http.StatusBadGateway, map[string]string{"error": "Could not start Alibaba Cloud login. Try again."})
	}
	sess.mu.Lock()
	sess.aliyunState = state
	sess.aliyunVerifier = verifier
	sess.oauthProvider = "alibaba"
	sess.oauthSite = site
	sess.oauthRegion = region
	sess.clientID = client.ClientID
	sess.deviceToken = ""
	sess.codeVerifier = ""
	sess.oauthComplete = false
	sess.oauthToken = ""
	sess.oauthRefresh = ""
	sess.oauthExpires = ""
	sess.oauthUser = controlUser{}
	sess.mu.Unlock()
	return managementJSON(http.StatusOK, map[string]any{
		"authorization_url": authURL,
		"redirect_uri":      aliyunOAuthRedirectURI,
		"site":              site,
		"region":            region,
	})
}

func (a *authProvider) handleAliyunComplete(req pluginapi.ManagementRequest) pluginapi.ManagementResponse {
	sess, base, errResp, ok := a.resolveRequestSession(req.Body, req.Query.Get("state"))
	if !ok {
		return errResp
	}
	var in aliyunCompleteInput
	if err := json.Unmarshal(req.Body, &in); err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "invalid request"})
	}
	sess.mu.Lock()
	expectedState := sess.aliyunState
	verifier := sess.aliyunVerifier
	provider := sess.oauthProvider
	site := sess.oauthSite
	region := sess.oauthRegion
	sess.mu.Unlock()
	if expectedState == "" || verifier == "" || provider != "alibaba" {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Alibaba Cloud login was not started. Reload the form and try again."})
	}
	if strings.TrimSpace(in.CallbackURL) == "" {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Paste the full callback URL from the browser address bar."})
	}
	code, err := parseAliyunCallback(in.CallbackURL, expectedState)
	if err != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Invalid callback URL: " + err.Error()})
	}
	if site == "" {
		site = normalizeAliyunSite(in.Site, base.Region)
	}
	if region == "" {
		region = aliyunConsoleRegion(base.Region, site)
	}
	client := a.aliyunClient(site, region)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tokens, err := client.ExchangeCode(ctx, code, verifier)
	if err != nil {
		return managementJSON(http.StatusBadGateway, map[string]string{"error": "Alibaba Cloud OAuth code exchange failed. Start the login again."})
	}
	sess.mu.Lock()
	sess.oauthToken = tokens.AccessToken
	sess.oauthRefresh = tokens.RefreshToken
	sess.oauthExpires = tokens.ExpiresAt.UTC().Format(time.RFC3339)
	sess.oauthProvider = "alibaba"
	sess.oauthSite = site
	sess.oauthRegion = region
	sess.clientID = client.ClientID
	sess.oauthComplete = true
	sess.aliyunState = ""
	sess.aliyunVerifier = ""
	sess.mu.Unlock()
	return managementJSON(http.StatusOK, map[string]any{
		"status": "complete",
		"site":   site,
		"region": region,
	})
}

func publicErrorMessage(err error) string {
	var pe *pluginabi.Error
	if errors.As(err, &pe) && pe != nil && strings.TrimSpace(pe.Message) != "" {
		return pe.Message
	}
	return "request failed"
}

func managementJSON(status int, v any) pluginapi.ManagementResponse {
	body, err := json.Marshal(v)
	if err != nil {
		body = []byte(`{"error":"encoding failed"}`)
		status = http.StatusInternalServerError
	}
	return pluginapi.ManagementResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": []string{"application/json; charset=utf-8"}, "Cache-Control": []string{"no-store"}},
		Body:       body,
	}
}

func (a *authProvider) getSession(state string) *loginSession {
	state = strings.TrimSpace(state)
	if state == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.logins[state]
}

func (a *authProvider) removeLoginSession(state string) {
	a.mu.Lock()
	delete(a.logins, state)
	a.mu.Unlock()
}

func (a *authProvider) sweepLoginSessions() {
	now := time.Now()
	a.mu.Lock()
	for state, sess := range a.logins {
		if now.After(sess.expiresAt) {
			delete(a.logins, state)
		}
	}
	a.mu.Unlock()
}

func (a *authProvider) closeAllLoginSessions() {
	a.mu.Lock()
	a.logins = map[string]*loginSession{}
	a.mu.Unlock()
}
