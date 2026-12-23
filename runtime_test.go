package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func TestRuntimeRegistrationAndStaticDispatch(t *testing.T) {
	rt, err := makePlugin(providerkit.CallerFunc(func(context.Context, string, []byte) ([]byte, error) {
		return nil, errors.New("no host callbacks in this test")
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	regRaw, _ := json.Marshal(struct {
		ConfigYAML    []byte `json:"config_yaml"`
		SchemaVersion uint32 `json:"schema_version"`
	}{
		ConfigYAML:    []byte("region: ap-southeast-1\nquota:\n  limits:\n    5h:\n      requests: 10\n"),
		SchemaVersion: pluginabi.SchemaVersion,
	})
	out := rt.Call(ctx, pluginabi.MethodPluginRegister, regRaw)
	var env pluginabi.Envelope
	if err := json.Unmarshal(out, &env); err != nil || !env.OK {
		t.Fatalf("register failed: %s (%v)", out, err)
	}
	var reg struct {
		SchemaVersion uint32 `json:"schema_version"`
		Metadata      pluginapi.Metadata
		Capabilities  struct {
			Auth      bool `json:"auth_provider"`
			Models    bool `json:"model_provider"`
			Registrar bool `json:"model_registrar"`
			Executor  bool `json:"executor"`
			Quota     bool `json:"quota_provider"`
			Usage     bool `json:"usage_plugin"`
			Mgmt      bool `json:"management_api"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(env.Result, &reg); err != nil {
		t.Fatal(err)
	}
	if reg.SchemaVersion != pluginabi.SchemaVersion {
		t.Fatalf("schema = %d", reg.SchemaVersion)
	}
	if reg.Metadata.Name != "Qwen/Alibaba Cloud" || reg.Metadata.Author != "l0w3l" || reg.Metadata.GitHubRepository == "" || reg.Metadata.Logo == "" {
		t.Fatalf("metadata = %#v", reg.Metadata)
	}
	if !reg.Capabilities.Auth || !reg.Capabilities.Models || !reg.Capabilities.Registrar || !reg.Capabilities.Executor || !reg.Capabilities.Quota || !reg.Capabilities.Usage || !reg.Capabilities.Mgmt {
		t.Fatalf("capabilities = %#v", reg.Capabilities)
	}

	// The provider must advertise an AI Providers / Login Providers entry.
	authOut := rt.Call(ctx, pluginabi.MethodAuthIdentifier, []byte(`{}`))
	var authEnv pluginabi.Envelope
	if err := json.Unmarshal(authOut, &authEnv); err != nil || !authEnv.OK {
		t.Fatalf("auth identifier missing: %s (%v)", authOut, err)
	}
	var authIdent struct {
		Identifier string `json:"identifier"`
	}
	if err := json.Unmarshal(authEnv.Result, &authIdent); err != nil || authIdent.Identifier != providerID {
		t.Fatalf("auth identifier = %s (%v)", authEnv.Result, err)
	}

	// Login page starts on loopback and supports the full auth flow.
	startRaw, _ := json.Marshal(pluginapi.AuthLoginStartRequest{Provider: providerID})
	startOut := rt.Call(ctx, pluginabi.MethodAuthLoginStart, startRaw)
	var startEnv pluginabi.Envelope
	if err := json.Unmarshal(startOut, &startEnv); err != nil || !startEnv.OK {
		t.Fatalf("login start failed: %s (%v)", startOut, err)
	}
	var started pluginapi.AuthLoginStartResponse
	if err := json.Unmarshal(startEnv.Result, &started); err != nil {
		t.Fatal(err)
	}
	if started.Provider != providerID || !strings.HasPrefix(started.URL, "/v0/resource/plugins/") || started.State == "" || started.ExpiresAt.IsZero() {
		t.Fatalf("login start response = %#v", started)
	}
	pollRaw, _ := json.Marshal(pluginapi.AuthLoginPollRequest{Provider: providerID, State: started.State})
	pollOut := rt.Call(ctx, pluginabi.MethodAuthLoginPoll, pollRaw)
	var pollEnv pluginabi.Envelope
	if err := json.Unmarshal(pollOut, &pollEnv); err != nil || !pollEnv.OK {
		t.Fatalf("login poll failed: %s (%v)", pollOut, err)
	}
	var polled pluginapi.AuthLoginPollResponse
	if err := json.Unmarshal(pollEnv.Result, &polled); err != nil || polled.Status != pluginapi.AuthLoginStatusPending {
		t.Fatalf("login poll = %s (%#v, %v)", pollEnv.Result, polled, err)
	}
	staticOut := rt.Call(ctx, pluginabi.MethodModelStatic, []byte(`{"plugin":{"Name":"qwencloud"}}`))
	var staticEnv pluginabi.Envelope
	if err := json.Unmarshal(staticOut, &staticEnv); err != nil || !staticEnv.OK {
		t.Fatalf("static models failed: %s", staticOut)
	}
	var models pluginapi.ModelResponse
	if err := json.Unmarshal(staticEnv.Result, &models); err != nil {
		t.Fatal(err)
	}
	if len(models.Models) < 60 {
		t.Fatalf("static models = %d", len(models.Models))
	}
	providerkit.AssertModelNamespace(t, modelNamespace, models.Models)

	execOut := rt.Call(ctx, pluginabi.MethodExecutorIdentifier, []byte(`{}`))
	var execEnv pluginabi.Envelope
	if err := json.Unmarshal(execOut, &execEnv); err != nil || !execEnv.OK || !strings.Contains(string(execEnv.Result), `"identifier":"qwencloud"`) {
		t.Fatalf("executor identifier = %s", execOut)
	}
	quotaOut := rt.Call(ctx, pluginabi.MethodQuotaIdentifier, []byte(`{}`))
	var quotaEnv pluginabi.Envelope
	if err := json.Unmarshal(quotaOut, &quotaEnv); err != nil || !quotaEnv.OK || !strings.Contains(string(quotaEnv.Result), `"identifier":"qwencloud"`) {
		t.Fatalf("quota identifier = %s", quotaOut)
	}
	rt.Call(ctx, pluginabi.MethodPluginShutdown, []byte(`{}`))
}
