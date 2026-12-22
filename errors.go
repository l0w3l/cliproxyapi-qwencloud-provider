package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func providerDisabledError() error {
	return &pluginabi.Error{Code: "provider_disabled", Message: "QwenCloud provider is disabled in plugin configuration", HTTPStatus: 503}
}

// classifyUpstreamError maps an upstream HTTP failure to a safe public error.
// Raw upstream bodies and transport details are never copied into messages.
func classifyUpstreamError(resp pluginapi.HTTPResponse) error {
	now := time.Now()
	retryAfter := providerkit.RetryAfterSeconds(resp.Headers.Get("Retry-After"), now)
	signal := upstreamErrorSignal(resp.Body)
	status := resp.StatusCode

	makeErr := func(code, message string, retryable, credentialScoped bool) error {
		e := &pluginabi.Error{
			Code:              code,
			Message:           message,
			HTTPStatus:        status,
			Retryable:         retryable,
			RetryAfterSeconds: retryAfter,
			CredentialScoped:  credentialScoped,
		}
		if e.RetryAfterSeconds == 0 {
			e.RetryAfterSeconds = providerkit.ResetRetryAfterSeconds(resp.Body, now)
		}
		if status < 400 || status > 599 {
			e.HTTPStatus = http.StatusBadGateway
		}
		return e
	}

	switch status {
	case http.StatusUnauthorized:
		if strings.Contains(signal, "quota") || strings.Contains(signal, "balance") || strings.Contains(signal, "arrear") {
			return makeErr("account_restricted", "QwenCloud account or billing is not active for this API key", false, true)
		}
		return makeErr("invalid_auth", "QwenCloud rejected the API key", false, false)
	case http.StatusForbidden:
		switch {
		case containsAny(signal, "data_inspection", "inappropriate", "content_filter", "sensitive"):
			return makeErr(pluginabi.ErrorCodeRequestScoped, "QwenCloud rejected the request content", false, false)
		case containsAny(signal, "model") && containsAny(signal, "not found", "not exist", "not support", "unsupported", "access", "permission", "denied", "unavailable", "not available", "not enabled", "no permission"):
			return makeErr(pluginabi.ErrorCodeModelNotFound, "model is not available for this API key", false, false)
		case containsAny(signal, "arrear", "balance", "credit", "billing", "overdue", "account", "restricted", "suspended", "disabled", "not activated", "real name", "quota", "insufficient"):
			return makeErr("account_restricted", "QwenCloud account is restricted or in arrears", false, true)
		default:
			return makeErr("permission_denied", "QwenCloud denied access for this API key", false, false)
		}
	case http.StatusNotFound:
		return makeErr(pluginabi.ErrorCodeModelNotFound, "QwenCloud model or endpoint was not found", false, false)
	case http.StatusTooManyRequests:
		// Rate-limit wording such as "rate limit exceeded" must not be
		// mistaken for quota exhaustion, so require an explicit quota signal.
		if containsAny(signal, "insufficient_quota", "quota", "exhaust", "allocationquota", "balance", "credit", "spending", "free tier", "freetier", "billing", "payment", "usage limit", "monthly limit", "plan limit") {
			return makeErr(pluginabi.ErrorCodeCredentialQuota, "QwenCloud quota or balance exhausted", true, true)
		}
		if containsAny(signal, "rate limit", "rate_limit", "ratelimit", "too many requests", "throttl", "tpm", "rpm", "qps", "concurrent", "capacity", "requests per") {
			return makeErr(pluginabi.ErrorCodeTransientRateLimit, "QwenCloud rate limit exceeded", true, false)
		}
		return makeErr("rate_limited", "QwenCloud throttled the request", true, false)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return makeErr("upstream_timeout", "QwenCloud upstream request timed out", true, false)
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		if containsAny(signal, "data_inspection", "inappropriate", "content_filter", "sensitive") {
			return makeErr(pluginabi.ErrorCodeRequestScoped, "QwenCloud rejected the request content", false, false)
		}
		return makeErr(pluginabi.ErrorCodeRequestScoped, "QwenCloud rejected the request", false, false)
	case http.StatusRequestEntityTooLarge:
		return makeErr(pluginabi.ErrorCodeRequestScoped, "request payload is too large for QwenCloud", false, false)
	}
	if status >= 500 && status <= 599 {
		return makeErr("upstream_unavailable", "QwenCloud upstream service error", status != http.StatusNotImplemented, false)
	}
	if status >= 400 && status <= 499 {
		return makeErr("upstream_error", "QwenCloud rejected the request", false, false)
	}
	return &pluginabi.Error{
		Code:       "upstream_error",
		Message:    "QwenCloud request failed",
		HTTPStatus: http.StatusBadGateway,
		Retryable:  true,
	}
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// upstreamErrorSignal extracts only search keywords from an error body. The
// returned text is never shown to users or logged.
func upstreamErrorSignal(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	limit := len(body)
	if limit > 4096 {
		limit = 4096
	}
	var decoded any
	if err := json.Unmarshal(body[:limit], &decoded); err == nil {
		var parts []string
		collectErrorStrings(decoded, &parts, 0)
		return strings.ToLower(strings.Join(parts, " | "))
	}
	return strings.ToLower(string(body[:limit]))
}

func collectErrorStrings(v any, out *[]string, depth int) {
	if depth > 6 {
		return
	}
	switch x := v.(type) {
	case string:
		if len(x) <= 1024 {
			*out = append(*out, x)
		}
	case map[string]any:
		for _, key := range []string{"error", "code", "type", "message", "msg", "status", "error_code", "error_msg", "detail"} {
			if child, ok := x[key]; ok {
				collectErrorStrings(child, out, depth+1)
			}
		}
	case []any:
		for _, child := range x {
			collectErrorStrings(child, out, depth+1)
		}
	}
}
