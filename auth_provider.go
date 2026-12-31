package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type authProvider struct {
	cfg *config

	mu               sync.Mutex
	logins           map[string]*loginSession
	publicOrigin     string
	authDir          string
	resourceBasePath func() string
	controlForRegion func(region string) *controlClient
	aliyunClientFor  func(site, region string) *aliyunClient
}

func newAuthProvider(cfg *config) *authProvider {
	return &authProvider{cfg: cfg, logins: map[string]*loginSession{}, controlForRegion: newControlClient, aliyunClientFor: newAliyunClient}
}

func (a *authProvider) Identifier() string { return providerID }

func (a *authProvider) Close() {
	if a == nil {
		return
	}
	a.closeAllLoginSessions()
}

func decodeAuthObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return nil, errors.New("auth payload must be a JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("auth payload has trailing data")
	}
	return fields, nil
}

func fieldString(fields map[string]any, name string) string {
	s, _ := fields[name].(string)
	return strings.TrimSpace(s)
}

func fieldBool(fields map[string]any, name string) bool {
	b, _ := fields[name].(bool)
	return b
}

func keyShortHash(apiKey string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(apiKey)))
	return hex.EncodeToString(sum[:5])
}

func authDisplayLabel(ac *authConfig, key string) string {
	if ac.Label != "" {
		return ac.Label
	}
	plan := "Pay-as-you-go"
	if ac.Plan == planTokenPlan {
		plan = "Token Plan"
	}
	if who := firstNonEmptyString(ac.Email, ac.AliyunID); who != "" {
		return fmt.Sprintf("Qwen %s (%s)", plan, who)
	}
	return fmt.Sprintf("Qwen %s (%s)", plan, keyShortHash(key)[:6])
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if v := strings.TrimSpace(value); v != "" {
			return v
		}
	}
	return ""
}

const (
	oauthRefreshIntervalSeconds  = int64(3600)
	aliyunRefreshIntervalSeconds = int64(2400)
	aliyunRefreshLead            = 20 * time.Minute
)

func parseOAuthExpiry(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

func applyOAuthAuthMetadata(meta map[string]any, ac *authConfig) {
	if meta == nil || ac == nil {
		return
	}
	token := strings.TrimSpace(ac.OAuthAccessToken)
	if token == "" {
		delete(meta, "access_token")
		delete(meta, "refresh_token")
		delete(meta, "refresh_interval_seconds")
		return
	}
	meta["access_token"] = token
	meta["refresh_interval_seconds"] = oauthRefreshIntervalFor(ac)
	if refresh := strings.TrimSpace(ac.OAuthRefreshToken); refresh != "" {
		meta["refresh_token"] = refresh
	} else {
		delete(meta, "refresh_token")
	}
}

func oauthRefreshIntervalFor(ac *authConfig) int64 {
	if ac != nil && ac.OAuthProvider == "alibaba" && strings.TrimSpace(ac.OAuthRefreshToken) != "" {
		return aliyunRefreshIntervalSeconds
	}
	return oauthRefreshIntervalSeconds
}

func aliyunRefreshDue(ac *authConfig, now time.Time) bool {
	if ac == nil || strings.TrimSpace(ac.OAuthRefreshToken) == "" {
		return false
	}
	if strings.TrimSpace(ac.OAuthAccessToken) == "" {
		return true
	}
	exp, ok := parseOAuthExpiry(ac.OAuthExpiresAt)
	if !ok {
		return true
	}
	return !now.Before(exp.Add(-aliyunRefreshLead))
}

func applyOAuthLifecycleMetadata(meta map[string]any, ac *authConfig) {
	if meta == nil || ac == nil {
		return
	}
	// These keys must always be present in Metadata even when empty: the host
	// merges existing auth-file metadata into re-login saves for keys missing
	// from Metadata, and would otherwise restore stale OAuth tokens over the
	// newly saved StorageJSON.
	meta["oauth_access_token"] = strings.TrimSpace(ac.OAuthAccessToken)
	meta["oauth_refresh_token"] = strings.TrimSpace(ac.OAuthRefreshToken)
	meta["oauth_expires_at"] = strings.TrimSpace(ac.OAuthExpiresAt)
	meta["oauth_client_id"] = strings.TrimSpace(ac.OAuthClientID)
	meta["oauth_provider"] = providerID
	meta["oauth_source"] = ac.OAuthProvider
	meta["oauth_site"] = ac.OAuthSite
	meta["oauth_connected"] = strings.TrimSpace(ac.OAuthAccessToken) != ""
}

func authKindForMetadata(ac *authConfig) string {
	if ac != nil && strings.TrimSpace(ac.OAuthAccessToken) != "" {
		return "oauth"
	}
	return "apikey"
}

func authNextRefreshAfter(ac *authConfig, now time.Time) time.Time {
	if ac != nil && strings.TrimSpace(ac.OAuthAccessToken) != "" {
		if exp, ok := parseOAuthExpiry(ac.OAuthExpiresAt); ok {
			if ac.OAuthProvider == "alibaba" && strings.TrimSpace(ac.OAuthRefreshToken) != "" {
				next := exp.Add(-aliyunRefreshLead)
				if next.After(now) {
					return next
				}
				return now.Add(30 * time.Second)
			}
			if exp.After(now) {
				return exp
			}
			return now.Add(5 * time.Second)
		}
	}
	return now.Add(12 * time.Hour)
}

func authDataFromFields(cfg *config, fields map[string]any, id, fileName string, rawStorage []byte) (pluginapi.AuthData, error) {
	if rawStorage == nil {
		var err error
		rawStorage, err = json.Marshal(fields)
		if err != nil {
			return pluginapi.AuthData{}, authError("cannot encode auth storage")
		}
	}
	ac, err := parseAuthConfig(cfg, rawStorage, nil)
	if err != nil {
		return pluginapi.AuthData{}, err
	}
	storage := make(map[string]any, len(fields))
	for k, v := range fields {
		storage[k] = v
	}
	storage["type"] = providerID
	storage["auth_kind"] = authKindForMetadata(ac)
	storage["oauth_provider"] = providerID
	storage["oauth_source"] = ac.OAuthProvider
	storageJSON, err := json.Marshal(storage)
	if err != nil {
		return pluginapi.AuthData{}, authError("cannot encode auth storage")
	}

	prefix := fieldString(fields, "prefix")
	if prefix != "" {
		normalized, err := providerkit.NormalizePrefix(prefix)
		if err != nil {
			return pluginapi.AuthData{}, authError("invalid auth prefix")
		}
		prefix = normalized
	}
	proxyURL := fieldString(fields, "proxy_url")
	disabled := fieldBool(fields, "disabled")

	attributes := map[string]string{
		"auth_provider": providerID,
		"plan_type":     string(ac.Plan),
	}
	for _, name := range []string{"weight", "priority"} {
		if raw, exists := fields[name]; exists {
			n, ok := numberToInt64(raw)
			if !ok || name == "weight" && n < 0 {
				return pluginapi.AuthData{}, authError("invalid weight or priority")
			}
			attributes[name] = strconv.FormatInt(n, 10)
		}
	}

	meta := map[string]any{
		"type":      providerID,
		"auth_kind": authKindForMetadata(ac),
		"plan_type": string(ac.Plan),
		"base_url":  ac.BaseURL,
		"region":    ac.Region,
		"edition":   ac.Edition,
		"disabled":  disabled,
	}
	applyOAuthLifecycleMetadata(meta, ac)
	if ac.Label != "" {
		meta["label"] = ac.Label
	}
	if prefix != "" {
		meta["prefix"] = prefix
	}
	if proxyURL != "" {
		meta["proxy_url"] = proxyURL
	}
	email := strings.TrimSpace(ac.Email)
	if email == "" && strings.Contains(ac.AliyunID, "@") {
		email = strings.TrimSpace(ac.AliyunID)
	}
	if email != "" {
		meta["email"] = email
	}
	if ac.AliyunID != "" {
		meta["aliyun_id"] = ac.AliyunID
	}
	applyOAuthAuthMetadata(meta, ac)
	for _, name := range []string{"weight", "priority"} {
		if v, ok := attributes[name]; ok {
			meta[name] = v
		}
	}

	baseName := filepath.Base(firstNonEmptyString(fileName, id))
	if baseName == "" || baseName == "." {
		baseName = fmt.Sprintf("%s-%s.json", providerID, keyShortHash(ac.APIKey))
	}
	authID := strings.TrimSpace(firstNonEmptyString(id, baseName))
	return pluginapi.AuthData{
		Provider:         providerID,
		ID:               authID,
		FileName:         baseName,
		Label:            authDisplayLabel(ac, ac.APIKey),
		Prefix:           prefix,
		ProxyURL:         proxyURL,
		Disabled:         disabled,
		StorageJSON:      storageJSON,
		Metadata:         meta,
		Attributes:       attributes,
		NextRefreshAfter: authNextRefreshAfter(ac, time.Now()),
	}, nil
}

func (a *authProvider) ParseAuth(_ context.Context, req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	if len(bytes.TrimSpace(req.RawJSON)) == 0 {
		return pluginapi.AuthParseResponse{}, nil
	}
	var probe struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(req.RawJSON, &probe); err != nil {
		return pluginapi.AuthParseResponse{}, nil
	}
	baseName := filepath.Base(firstNonEmptyString(req.FileName, req.Path))
	lowerName := strings.ToLower(baseName)
	probeType := strings.TrimSpace(probe.Type)
	typeMatches := strings.EqualFold(probeType, providerID) || strings.EqualFold(probeType, legacyProviderID)
	nameMatches := strings.HasPrefix(lowerName, providerID+"-") || strings.HasPrefix(lowerName, legacyProviderID+"-")
	if !typeMatches && !nameMatches {
		return pluginapi.AuthParseResponse{}, nil
	}
	fields, err := decodeAuthObject(req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}, nil
	}
	if _, err := parseAuthConfig(a.cfg, req.RawJSON, nil); err != nil {
		return pluginapi.AuthParseResponse{}, nil
	}
	data, err := authDataFromFields(a.cfg, fields, fieldString(fields, "id"), firstNonEmptyString(baseName, req.FileName, req.Path), req.RawJSON)
	if err != nil {
		return pluginapi.AuthParseResponse{}, err
	}
	return pluginapi.AuthParseResponse{Handled: true, Auth: data}, nil
}

func (a *authProvider) RefreshAuth(ctx context.Context, req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	if len(bytes.TrimSpace(req.StorageJSON)) == 0 {
		return pluginapi.AuthRefreshResponse{}, authError("auth storage is empty")
	}
	fields, err := decodeAuthObject(req.StorageJSON)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, authError("invalid auth storage")
	}
	ac, err := parseAuthConfig(a.cfg, req.StorageJSON, req.Metadata)
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, err
	}
	now := time.Now().UTC()
	if strings.TrimSpace(ac.OAuthAccessToken) != "" {
		if ac.OAuthProvider == "alibaba" && strings.TrimSpace(ac.OAuthRefreshToken) != "" {
			if aliyunRefreshDue(ac, now) {
				client := newAliyunClient(ac.OAuthSite, ac.Region)
				if a != nil && a.aliyunClientFor != nil {
					client = a.aliyunClientFor(ac.OAuthSite, ac.Region)
				}
				tokens, refreshErr := client.RefreshTokens(ctx, ac.OAuthRefreshToken)
				if refreshErr == nil {
					refreshToken := strings.TrimSpace(tokens.RefreshToken)
					if refreshToken == "" {
						refreshToken = ac.OAuthRefreshToken
					}
					fields["oauth_access_token"] = tokens.AccessToken
					fields["oauth_refresh_token"] = refreshToken
					fields["oauth_expires_at"] = tokens.ExpiresAt.UTC().Format(time.RFC3339)
					fields["oauth_provider"] = providerID
					fields["oauth_source"] = "alibaba"
					fields["auth_kind"] = "oauth"
					fields["access_token"] = tokens.AccessToken
					fields["refresh_token"] = refreshToken
					rawStorage, marshalErr := json.Marshal(fields)
					if marshalErr != nil {
						return pluginapi.AuthRefreshResponse{}, authError("cannot encode auth storage")
					}
					// Parse the freshly persisted fields WITHOUT req.Metadata: host metadata
					// still carries the previous OAuth lifecycle values and would otherwise
					// override the rotated token pair.
					ac, err = parseAuthConfig(a.cfg, rawStorage, nil)
					if err != nil {
						return pluginapi.AuthRefreshResponse{}, err
					}
					req.StorageJSON = rawStorage
				} else if isTerminalOAuthRefreshError(refreshErr) {
					return pluginapi.AuthRefreshResponse{}, &pluginabi.Error{
						Code:       "refresh_token_invalidated",
						Message:    "Alibaba Cloud OAuth session expired; reconnect the account in AI Providers",
						HTTPStatus: http.StatusUnauthorized,
					}
				} else {
					return pluginapi.AuthRefreshResponse{}, &pluginabi.Error{
						Code:       "refresh_failed",
						Message:    "Alibaba Cloud OAuth refresh failed; retry shortly",
						HTTPStatus: http.StatusBadGateway,
					}
				}
			}
		} else if oauthTokenExpired(ac.OAuthExpiresAt, now) {
			providerName := "QwenCloud"
			if ac.OAuthProvider == "alibaba" {
				providerName = "Alibaba Cloud"
			}
			return pluginapi.AuthRefreshResponse{}, &pluginabi.Error{
				Code:       "refresh_token_expired",
				Message:    providerName + " OAuth session expired; reconnect the account in AI Providers",
				HTTPStatus: http.StatusUnauthorized,
			}
		}
	}
	meta := make(map[string]any, len(req.Metadata)+12)
	for k, v := range req.Metadata {
		meta[k] = v
	}
	meta["type"] = providerID
	meta["auth_kind"] = authKindForMetadata(ac)
	meta["plan_type"] = string(ac.Plan)
	meta["base_url"] = ac.BaseURL
	meta["region"] = ac.Region
	meta["edition"] = ac.Edition
	applyOAuthLifecycleMetadata(meta, ac)
	if ac.Email != "" {
		meta["email"] = ac.Email
	}
	if ac.AliyunID != "" {
		meta["aliyun_id"] = ac.AliyunID
	}
	applyOAuthAuthMetadata(meta, ac)
	attrs := make(map[string]string, len(req.Attributes)+2)
	for k, v := range req.Attributes {
		attrs[k] = v
	}
	if attrs["auth_provider"] == "" {
		attrs["auth_provider"] = providerID
	}
	attrs["plan_type"] = string(ac.Plan)
	label := fieldString(fields, "label")
	if label == "" {
		label = ac.Label
	}
	if label == "" {
		label = authDisplayLabel(ac, ac.APIKey)
	}
	prefix := fieldString(fields, "prefix")
	proxyURL := fieldString(fields, "proxy_url")
	disabled := fieldBool(fields, "disabled")
	authID := firstNonEmptyString(req.AuthID, fieldString(fields, "id"))
	fileName := filepath.Base(firstNonEmptyString(req.AuthID))
	next := authNextRefreshAfter(ac, now)
	return pluginapi.AuthRefreshResponse{
		Auth: pluginapi.AuthData{
			Provider:         providerID,
			ID:               authID,
			FileName:         fileName,
			Label:            label,
			Prefix:           prefix,
			ProxyURL:         proxyURL,
			Disabled:         disabled,
			StorageJSON:      bytes.Clone(req.StorageJSON),
			Metadata:         meta,
			Attributes:       attrs,
			NextRefreshAfter: next,
		},
		NextRefreshAfter: next,
	}, nil
}

func isTerminalOAuthRefreshError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "rejected") || strings.Contains(lower, "invalid") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "expired")
}
