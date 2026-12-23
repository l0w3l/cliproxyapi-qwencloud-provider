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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type authProvider struct {
	cfg *config

	mu               sync.Mutex
	logins           map[string]*loginSession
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
	storage["auth_kind"] = "apikey"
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
		"type":            providerID,
		"auth_kind":       "apikey",
		"plan_type":       string(ac.Plan),
		"base_url":        ac.BaseURL,
		"region":          ac.Region,
		"edition":         ac.Edition,
		"oauth_connected": ac.OAuthAccessToken != "",
		"oauth_provider":  ac.OAuthProvider,
		"oauth_site":      ac.OAuthSite,
		"disabled":        disabled,
	}
	if ac.Label != "" {
		meta["label"] = ac.Label
	}
	if prefix != "" {
		meta["prefix"] = prefix
	}
	if proxyURL != "" {
		meta["proxy_url"] = proxyURL
	}
	if ac.Email != "" {
		meta["email"] = ac.Email
	}
	if ac.AliyunID != "" {
		meta["aliyun_id"] = ac.AliyunID
	}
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
		NextRefreshAfter: time.Now().Add(12 * time.Hour),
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

func (a *authProvider) RefreshAuth(_ context.Context, req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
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
	meta := make(map[string]any, len(req.Metadata)+8)
	for k, v := range req.Metadata {
		meta[k] = v
	}
	meta["type"] = providerID
	meta["auth_kind"] = "apikey"
	meta["plan_type"] = string(ac.Plan)
	meta["base_url"] = ac.BaseURL
	meta["region"] = ac.Region
	meta["edition"] = ac.Edition
	meta["oauth_connected"] = ac.OAuthAccessToken != ""
	meta["oauth_provider"] = ac.OAuthProvider
	meta["oauth_site"] = ac.OAuthSite
	if ac.Email != "" {
		meta["email"] = ac.Email
	}
	if ac.AliyunID != "" {
		meta["aliyun_id"] = ac.AliyunID
	}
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
	next := time.Now().Add(12 * time.Hour)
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
