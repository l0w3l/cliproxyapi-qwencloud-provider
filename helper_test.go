package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeHTTPClient struct {
	mu       sync.Mutex
	calls    int
	requests []pluginapi.HTTPRequest
	do       func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
	stream   func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPStreamResponse, error)
}

func (f *fakeHTTPClient) Do(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	f.mu.Lock()
	f.calls++
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.do != nil {
		return f.do(ctx, req)
	}
	return pluginapi.HTTPResponse{}, errors.New("unexpected Do")
}

func (f *fakeHTTPClient) DoStream(ctx context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPStreamResponse, error) {
	f.mu.Lock()
	f.calls++
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.stream != nil {
		return f.stream(ctx, req)
	}
	return pluginapi.HTTPStreamResponse{}, errors.New("unexpected DoStream")
}

func mustConfig(t *testing.T, raw string) *config {
	t.Helper()
	cfg, err := parseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}
	return cfg
}

func storageJSON(t *testing.T, fields map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("marshal storage: %v", err)
	}
	return raw
}

func testAuthStorage(t *testing.T, key string, extra map[string]any) []byte {
	t.Helper()
	fields := map[string]any{
		"type":      "qwencloud",
		"auth_kind": "apikey",
		"api_key":   key,
	}
	for k, v := range extra {
		fields[k] = v
	}
	return storageJSON(t, fields)
}

func simulateHostHTTP(req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	return pluginapi.HTTPResponse{}, errors.New("host HTTP not configured in this test")
}
