package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type recoveryCandidate struct {
	Name   string
	Label  string
	Fields map[string]any
}

func cloneAnyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// findRecoveryBase locates the stored Qwen credential that the targeted
// re-login dialog is recovering. It only auto-selects when the choice is
// unambiguous: a single credential, or a single one whose OAuth session has
// expired.
func (a *authProvider) findRecoveryBase(authDir string, now time.Time) *recoveryCandidate {
	if a == nil || a.cfg == nil {
		return nil
	}
	authDir = strings.TrimSpace(authDir)
	if authDir == "" {
		return nil
	}
	entries, err := os.ReadDir(authDir)
	if err != nil {
		return nil
	}
	candidates := make([]recoveryCandidate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		info, errInfo := entry.Info()
		if errInfo != nil || info.Size() <= 0 || info.Size() > 1<<20 {
			continue
		}
		raw, errRead := os.ReadFile(filepath.Join(authDir, name))
		if errRead != nil {
			continue
		}
		var probe struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &probe) != nil {
			continue
		}
		lowerName := strings.ToLower(name)
		probeType := strings.TrimSpace(probe.Type)
		typeMatches := strings.EqualFold(probeType, providerID) || strings.EqualFold(probeType, legacyProviderID)
		nameMatches := strings.HasPrefix(lowerName, providerID+"-") || strings.HasPrefix(lowerName, legacyProviderID+"-")
		if !typeMatches && !nameMatches {
			continue
		}
		fields, errDecode := decodeAuthObject(raw)
		if errDecode != nil {
			continue
		}
		ac, errParse := parseAuthConfig(a.cfg, raw, nil)
		if errParse != nil || strings.TrimSpace(ac.APIKey) == "" {
			continue
		}
		label := ac.Label
		if label == "" {
			label = authDisplayLabel(ac, ac.APIKey)
		}
		candidates = append(candidates, recoveryCandidate{Name: name, Label: label, Fields: fields})
	}
	if len(candidates) == 1 {
		return &candidates[0]
	}
	if len(candidates) == 0 {
		return nil
	}
	expired := make([]recoveryCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if credentialNeedsReauth(candidate.Fields, now) {
			expired = append(expired, candidate)
		}
	}
	if len(expired) == 1 {
		return &expired[0]
	}
	return nil
}

func credentialNeedsReauth(fields map[string]any, now time.Time) bool {
	token := fieldString(fields, "oauth_access_token")
	if token == "" {
		return strings.EqualFold(fieldString(fields, "auth_kind"), "oauth")
	}
	exp, ok := parseOAuthExpiry(fieldString(fields, "oauth_expires_at"))
	if !ok || exp.After(now) {
		return false
	}
	return true
}
