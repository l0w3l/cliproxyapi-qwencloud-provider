package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const providerVersion = "0.5.2"

type qwenExecutor struct {
	cfg *config
	pt  providerkit.Passthrough
}

func newExecutor(cfg *config) *qwenExecutor {
	e := &qwenExecutor{cfg: cfg}
	e.pt = providerkit.Passthrough{
		Provider:      providerID,
		BuildRequest:  e.buildRequest,
		PrepareHTTP:   e.prepareHTTP,
		ClassifyError: classifyUpstreamError,
	}
	return e
}

func (e *qwenExecutor) Identifier() string { return providerID }

func (e *qwenExecutor) buildRequest(_ context.Context, r pluginapi.ExecutorRequest) (pluginapi.HTTPRequest, error) {
	if !e.cfg.Enabled {
		return pluginapi.HTTPRequest{}, providerDisabledError()
	}
	auth, err := parseAuthConfig(e.cfg, r.StorageJSON, r.AuthMetadata)
	if err != nil {
		return pluginapi.HTTPRequest{}, err
	}
	body, _, err := prepareChatPayload(r.Payload, r.Model, auth, r.Stream)
	if err != nil {
		return pluginapi.HTTPRequest{}, err
	}
	endpoint := auth.chatCompletionsURL()
	if err := validateEndpointURL(endpoint, false, false); err != nil {
		return pluginapi.HTTPRequest{}, &pluginabi.Error{Code: "invalid_auth", Message: "resolved upstream endpoint is invalid", HTTPStatus: 400}
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+auth.APIKey)
	headers.Set("Content-Type", "application/json")
	if r.Stream {
		headers.Set("Accept", "text/event-stream")
	} else {
		headers.Set("Accept", "application/json")
	}
	headers.Set("User-Agent", "cliproxyapi-qwencloud-provider/"+providerVersion)
	return pluginapi.HTTPRequest{Method: http.MethodPost, URL: endpoint, Headers: headers, Body: body}, nil
}

func (e *qwenExecutor) prepareHTTP(_ context.Context, r pluginapi.ExecutorHTTPRequest) (pluginapi.HTTPRequest, error) {
	if !e.cfg.Enabled {
		return pluginapi.HTTPRequest{}, providerDisabledError()
	}
	auth, err := parseAuthConfig(e.cfg, r.StorageJSON, r.Metadata)
	if err != nil {
		return pluginapi.HTTPRequest{}, err
	}
	base, err := url.Parse(auth.BaseURL)
	if err != nil || base == nil || base.Host == "" {
		return pluginapi.HTTPRequest{}, &pluginabi.Error{Code: "invalid_auth", Message: "resolved upstream endpoint is invalid", HTTPStatus: 400}
	}
	target, err := url.Parse(r.URL)
	if err != nil || target == nil || target.Host == "" || target.User != nil || target.Fragment != "" {
		return pluginapi.HTTPRequest{}, invalidRequestError("upstream HTTP request URL is invalid")
	}
	if !strings.EqualFold(target.Scheme, base.Scheme) || !strings.EqualFold(target.Host, base.Host) {
		return pluginapi.HTTPRequest{}, invalidRequestError("upstream HTTP request host is not trusted")
	}
	if strings.ToLower(target.Scheme) != "https" && !(strings.ToLower(target.Scheme) == "http" && isLoopbackHost(target.Hostname())) {
		return pluginapi.HTTPRequest{}, invalidRequestError("upstream HTTP request must use HTTPS")
	}
	headers := r.Headers.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Del("Authorization")
	headers.Del("Proxy-Authorization")
	headers.Del("Api-Key")
	headers.Del("X-Api-Key")
	headers.Set("Authorization", "Bearer "+auth.APIKey)
	headers.Set("User-Agent", "cliproxyapi-qwencloud-provider/"+providerVersion)
	method := strings.ToUpper(strings.TrimSpace(r.Method))
	if method == "" {
		method = http.MethodGet
	}
	return pluginapi.HTTPRequest{Method: method, URL: target.String(), Headers: headers, Body: r.Body}, nil
}

func (e *qwenExecutor) Execute(ctx context.Context, r pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	if !e.cfg.Enabled {
		return pluginapi.ExecutorResponse{}, providerDisabledError()
	}
	resp, err := e.pt.Execute(ctx, r)
	if err != nil {
		return resp, err
	}
	resp.Payload = rewriteResponsePayload(resp.Payload)
	return resp, nil
}

func (e *qwenExecutor) ExecuteStream(ctx context.Context, r pluginapi.ExecutorRequest) (pluginapi.ExecutorStreamResponse, error) {
	if !e.cfg.Enabled {
		return pluginapi.ExecutorStreamResponse{}, providerDisabledError()
	}
	resp, err := e.pt.ExecuteStream(ctx, r)
	if err != nil {
		return resp, err
	}
	if resp.Chunks == nil {
		return resp, nil
	}
	in := resp.Chunks
	out := make(chan pluginapi.ExecutorStreamChunk)
	go func() {
		defer close(out)
		defer func() {
			if recovered := recover(); recovered != nil {
				select {
				case out <- pluginapi.ExecutorStreamChunk{Err: &pluginabi.Error{Code: "plugin_error", Message: "stream processing failed", HTTPStatus: 500}}:
				case <-ctx.Done():
				}
			}
		}()
		for chunk := range in {
			if chunk.Err != nil {
				select {
				case out <- pluginapi.ExecutorStreamChunk{Err: chunk.Err}:
				case <-ctx.Done():
				}
				return
			}
			if len(chunk.Payload) == 0 {
				continue
			}
			payload := rewriteResponseStreamChunk(chunk.Payload)
			select {
			case out <- pluginapi.ExecutorStreamChunk{Payload: payload}:
			case <-ctx.Done():
				return
			}
		}
	}()
	resp.Chunks = out
	return resp, nil
}

func (e *qwenExecutor) CountTokens(ctx context.Context, r pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	return e.pt.CountTokens(ctx, r)
}

func (e *qwenExecutor) HttpRequest(ctx context.Context, r pluginapi.ExecutorHTTPRequest) (pluginapi.ExecutorHTTPResponse, error) {
	return e.pt.HttpRequest(ctx, r)
}

var _ pluginapi.ProviderExecutor = (*qwenExecutor)(nil)
