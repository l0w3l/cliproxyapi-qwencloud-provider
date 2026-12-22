package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

//go:embed login.html
var loginPageHTML string

const loginSessionTTL = 10 * time.Minute

type loginSession struct {
	mu        sync.Mutex
	state     string
	createdAt time.Time
	expiresAt time.Time

	// Optional QwenCloud account device flow used for official Token Plan quota.
	clientID      string
	deviceToken   string
	codeVerifier  string
	oauthToken    string
	oauthRefresh  string
	oauthExpires  string
	oauthUser     controlUser
	oauthComplete bool

	done     bool
	authData pluginapi.AuthData
	errMsg   string

	server *http.Server
	addr   string
}

func (s *loginSession) closeServer() {
	s.mu.Lock()
	srv := s.server
	s.server = nil
	s.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func loginRandomState() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func loginValidState(expected, got string) bool {
	if expected == "" || len(expected) != len(got) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}

func writeLoginJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func publicErrorMessage(err error) string {
	var pe *pluginabi.Error
	if errors.As(err, &pe) && pe != nil && strings.TrimSpace(pe.Message) != "" {
		return pe.Message
	}
	return "request failed"
}

func (a *authProvider) StartLogin(_ context.Context, _ pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	sess, err := a.startLoginSession()
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, err
	}
	return pluginapi.AuthLoginStartResponse{
		Provider:  providerID,
		URL:       fmt.Sprintf("http://%s/login?state=%s", sess.addr, sess.state),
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

func (a *authProvider) startLoginSession() (*loginSession, error) {
	a.sweepLoginSessions()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("bind local login server failed")
	}
	now := time.Now()
	sess := &loginSession{
		state:     loginRandomState(),
		createdAt: now,
		expiresAt: now.Add(loginSessionTTL),
		addr:      ln.Addr().String(),
	}

	page := strings.ReplaceAll(loginPageHTML, "__DEFAULT_REGION__", a.cfg.Region)

	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !loginValidState(sess.state, r.URL.Query().Get("state")) {
			http.Error(w, "invalid or expired login state", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(page))
	})

	mux.HandleFunc("/api/oauth/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeLoginJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !loginValidState(sess.state, r.URL.Query().Get("state")) {
			writeLoginJSON(w, http.StatusForbidden, map[string]string{"error": "invalid state"})
			return
		}
		client := newControlClient(a.cfg.Region)
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		init, err := client.StartDeviceFlow(ctx)
		if err != nil {
			writeLoginJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not start account login. Try again."})
			return
		}
		sess.mu.Lock()
		sess.clientID = init.ClientID
		sess.deviceToken = init.Token
		sess.codeVerifier = init.CodeVerifier
		sess.oauthComplete = false
		sess.mu.Unlock()
		writeLoginJSON(w, http.StatusOK, map[string]any{
			"verification_url": init.VerificationURL,
			"expires_in":       init.ExpiresIn,
			"interval":         init.Interval,
		})
	})

	pollOAuthOnce := func(ctx context.Context) (string, controlUser, error) {
		sess.mu.Lock()
		if sess.oauthComplete {
			user := sess.oauthUser
			sess.mu.Unlock()
			return "complete", user, nil
		}
		clientID, token, verifier := sess.clientID, sess.deviceToken, sess.codeVerifier
		sess.mu.Unlock()
		if clientID == "" || token == "" {
			return "not_started", controlUser{}, nil
		}
		client := newControlClient(a.cfg.Region)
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

	mux.HandleFunc("/api/oauth/poll", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeLoginJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !loginValidState(sess.state, r.URL.Query().Get("state")) {
			writeLoginJSON(w, http.StatusForbidden, map[string]string{"error": "invalid state"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		status, user, err := pollOAuthOnce(ctx)
		if err != nil {
			writeLoginJSON(w, http.StatusBadGateway, map[string]string{"error": "Account login poll failed. Try again."})
			return
		}
		if status == "not_started" {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "account login not started"})
			return
		}
		if status == "complete" {
			writeLoginJSON(w, http.StatusOK, map[string]any{"status": "complete", "user": user})
			return
		}
		writeLoginJSON(w, http.StatusOK, map[string]any{"status": status})
	})

	mux.HandleFunc("/api/save", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeLoginJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		if !loginValidState(sess.state, r.URL.Query().Get("state")) {
			writeLoginJSON(w, http.StatusForbidden, map[string]string{"error": "invalid state"})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "failed to read request"})
			return
		}
		var in struct {
			APIKey   string `json:"api_key"`
			Label    string `json:"label"`
			Region   string `json:"region"`
			Edition  string `json:"edition"`
			BaseURL  string `json:"base_url"`
			PlanType string `json:"plan_type"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		apiKey := strings.TrimSpace(in.APIKey)
		if apiKey == "" || len(apiKey) > 4096 || apiKeyBadChar.MatchString(apiKey) {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid API key"})
			return
		}
		if !strings.HasPrefix(apiKey, "sk-") || len(apiKey) < 12 {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "API key must start with sk-sp- (Token Plan) or sk- (PAYG)"})
			return
		}
		region := strings.ToLower(strings.TrimSpace(in.Region))
		if region == "" {
			region = a.cfg.Region
		}
		if !regionPattern.MatchString(region) {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid region"})
			return
		}
		edition := "PERSONAL"
		switch strings.ToLower(strings.TrimSpace(in.Edition)) {
		case "", "personal", "individual":
			edition = "PERSONAL"
		case "team":
			edition = "TEAM"
		default:
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid edition"})
			return
		}
		customBase := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
		if customBase != "" {
			if err := validateEndpointURL(customBase, false, false); err != nil {
				writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": "custom base URL must use https:// (or localhost HTTP)"})
				return
			}
		}
		planChoice := strings.ToLower(strings.TrimSpace(in.PlanType))
		if planChoice == "" {
			planChoice = "auto"
		}

		// Final synchronous OAuth poll when the user saves right after approving in another tab.
		oauthStatus := "not_started"
		sess.mu.Lock()
		hasFlow := sess.deviceToken != "" && !sess.oauthComplete
		alreadyComplete := sess.oauthComplete
		sess.mu.Unlock()
		if alreadyComplete {
			oauthStatus = "complete"
		} else if hasFlow {
			pollCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			st, _, pollErr := pollOAuthOnce(pollCtx)
			cancel()
			if pollErr != nil {
				oauthStatus = "error"
			} else if st != "" {
				oauthStatus = st
			}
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
		if planChoice == "auto" || planChoice == "" {
			if strings.HasPrefix(apiKey, "sk-sp-") {
				fields["plan_type"] = string(planTokenPlan)
			} else {
				fields["plan_type"] = string(planPayg)
			}
		} else {
			fields["plan_type"] = planChoice
		}
		sess.mu.Lock()
		if sess.oauthToken != "" {
			fields["oauth_access_token"] = sess.oauthToken
			fields["oauth_refresh_token"] = sess.oauthRefresh
			fields["oauth_expires_at"] = sess.oauthExpires
			fields["oauth_client_id"] = sess.clientID
		}
		if sess.oauthUser.Email != "" {
			fields["email"] = sess.oauthUser.Email
		}
		if sess.oauthUser.AliyunID != "" {
			fields["aliyun_id"] = sess.oauthUser.AliyunID
		}
		sess.mu.Unlock()

		rawFields, err := json.Marshal(fields)
		if err != nil {
			writeLoginJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot encode credential"})
			return
		}
		ac, err := parseAuthConfig(a.cfg, rawFields, nil)
		if err != nil {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": publicErrorMessage(err)})
			return
		}
		fileName := fmt.Sprintf("%s-%s.json", providerID, keyShortHash(apiKey))
		authData, err := authDataFromFields(a.cfg, fields, fileName, fileName, rawFields)
		if err != nil {
			writeLoginJSON(w, http.StatusBadRequest, map[string]string{"error": publicErrorMessage(err)})
			return
		}
		sess.mu.Lock()
		sess.authData = authData
		sess.done = true
		sess.mu.Unlock()
		writeLoginJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"id":              authData.ID,
			"label":           authData.Label,
			"plan_type":       string(ac.Plan),
			"base_url":        ac.BaseURL,
			"oauth_connected": ac.OAuthAccessToken != "",
			"oauth_status":    oauthStatus,
		})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	sess.server = srv
	a.mu.Lock()
	a.logins[sess.state] = sess
	a.mu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			sess.mu.Lock()
			sess.errMsg = "local login server stopped"
			sess.mu.Unlock()
		}
	}()
	time.AfterFunc(loginSessionTTL, func() {
		a.removeLoginSession(sess.state)
	})
	return sess, nil
}

func (a *authProvider) removeLoginSession(state string) {
	a.mu.Lock()
	sess := a.logins[state]
	delete(a.logins, state)
	a.mu.Unlock()
	if sess != nil {
		sess.closeServer()
	}
}

func (a *authProvider) sweepLoginSessions() {
	now := time.Now()
	var expired []*loginSession
	a.mu.Lock()
	for state, sess := range a.logins {
		if now.After(sess.expiresAt) {
			expired = append(expired, sess)
			delete(a.logins, state)
		}
	}
	a.mu.Unlock()
	for _, sess := range expired {
		sess.closeServer()
	}
}

func (a *authProvider) closeAllLoginSessions() {
	a.mu.Lock()
	all := make([]*loginSession, 0, len(a.logins))
	for state, sess := range a.logins {
		all = append(all, sess)
		delete(a.logins, state)
	}
	a.mu.Unlock()
	for _, sess := range all {
		sess.closeServer()
	}
}
