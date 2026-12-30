package main

import (
	"context"
	"strings"
	"sync"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/TogetherWeOwn/cliproxy-provider-kit/cabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func main() {}

func init() {
	if err := cabi.Export(makePlugin); err != nil {
		panic("cannot install qwen-alibaba plugin factory")
	}
}

type instance struct {
	cfg      *config
	models   *modelsProvider
	executor *qwenExecutor
	quota    *quotaProvider
	auth     *authProvider
}

type plugin struct {
	mu               sync.RWMutex
	inst             *instance
	resourceBasePath string
}

func (p *plugin) current() (*instance, error) {
	p.mu.RLock()
	inst := p.inst
	p.mu.RUnlock()
	if inst == nil {
		return nil, &pluginabi.Error{Code: "not_ready", Message: "Qwen/Alibaba Cloud plugin is not configured", HTTPStatus: 503}
	}
	return inst, nil
}

func makePlugin(host providerkit.Caller) (*providerkit.Runtime, error) {
	p := &plugin{}
	def := providerkit.Definition{
		Metadata: pluginapi.Metadata{
			Name:             "Qwen/Alibaba Cloud",
			Version:          providerVersion,
			Author:           "l0w3l",
			GitHubRepository: "https://github.com/l0w3l/cliproxyapi-qwencloud-provider",
			Logo:             defaultResourceBase + logoResourcePath + "?v=" + providerVersion,
			ConfigFields: []pluginapi.ConfigField{
				{Name: "region", Type: pluginapi.ConfigFieldTypeString, Default: defaultRegion, Description: "Default region for auth files and API endpoints."},
				{Name: "payg_base_url", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Optional PAYG base URL; empty selects the official regional endpoint."},
				{Name: "token_plan_base_url", Type: pluginapi.ConfigFieldTypeString, Default: defaultTokenPlanBaseURL, Description: "Token Plan OpenAI-compatible base URL."},
				{Name: "payg_models_url", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Optional PAYG model-list URL; empty uses the configured base URL /models."},
				{Name: "public_base_url", Type: pluginapi.ConfigFieldTypeString, Default: "", Description: "Optional external CLIProxyAPI base URL for login links; auto-detected from Management UI requests."},
			},
		},
		ModelNamespace: modelNamespace,
		Configure: func(_ context.Context, raw []byte) error {
			cfg, err := parseConfig(raw)
			if err != nil {
				return err
			}
			next := &instance{cfg: cfg}
			next.models = newModelsProvider(cfg)
			next.executor = newExecutor(cfg)
			next.quota = newQuotaProvider(cfg, nil)
			next.auth = newAuthProvider(cfg)
			next.auth.resourceBasePath = func() string {
				p.mu.RLock()
				defer p.mu.RUnlock()
				return p.resourceBasePath
			}
			p.mu.Lock()
			previous := p.inst
			p.inst = next
			p.mu.Unlock()
			if previous != nil && previous.auth != nil {
				previous.auth.Close()
			}
			return nil
		},
		OnQuiesce: func(context.Context) error {
			p.closeLogins()
			return nil
		},
		OnShutdown: func(context.Context) error {
			p.closeLogins()
			return nil
		},
		ConfigEquivalent: configsEquivalent,
		Capabilities: pluginapi.Capabilities{
			AuthProvider:          p,
			ManagementAPI:         p,
			ModelRegistrar:        p,
			ModelProvider:         p,
			Executor:              p,
			ExecutorModelScope:    pluginapi.ExecutorModelScopeBoth,
			ExecutorInputFormats:  []string{"openai"},
			ExecutorOutputFormats: []string{"openai"},
			QuotaProvider:         p,
			UsagePlugin:           p,
		},
	}
	return providerkit.New(def, host)
}

func (p *plugin) RegisterModels(ctx context.Context, req pluginapi.ModelRegistrationRequest) (pluginapi.ModelRegistrationResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ModelRegistrationResponse{}, err
	}
	return inst.models.RegisterModels(ctx, req)
}

func (p *plugin) StaticModels(ctx context.Context, req pluginapi.StaticModelRequest) (pluginapi.ModelResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	return inst.models.StaticModels(ctx, req)
}

func (p *plugin) ModelsForAuth(ctx context.Context, req pluginapi.AuthModelRequest) (pluginapi.ModelResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ModelResponse{}, err
	}
	return inst.models.ModelsForAuth(ctx, req)
}

func (p *plugin) Identifier() string { return providerID }

func (p *plugin) CredentialProviders() []string {
	return []string{providerID, legacyProviderID}
}

func (p *plugin) closeLogins() {
	p.mu.RLock()
	inst := p.inst
	p.mu.RUnlock()
	if inst != nil && inst.auth != nil {
		inst.auth.Close()
	}
}

func (p *plugin) ParseAuth(ctx context.Context, req pluginapi.AuthParseRequest) (pluginapi.AuthParseResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.AuthParseResponse{}, err
	}
	return inst.auth.ParseAuth(ctx, req)
}

func (p *plugin) StartLogin(ctx context.Context, req pluginapi.AuthLoginStartRequest) (pluginapi.AuthLoginStartResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.AuthLoginStartResponse{}, err
	}
	return inst.auth.StartLogin(ctx, req)
}

func (p *plugin) PollLogin(ctx context.Context, req pluginapi.AuthLoginPollRequest) (pluginapi.AuthLoginPollResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.AuthLoginPollResponse{}, err
	}
	return inst.auth.PollLogin(ctx, req)
}

func (p *plugin) RefreshAuth(ctx context.Context, req pluginapi.AuthRefreshRequest) (pluginapi.AuthRefreshResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.AuthRefreshResponse{}, err
	}
	return inst.auth.RefreshAuth(ctx, req)
}

func (p *plugin) RegisterManagement(ctx context.Context, req pluginapi.ManagementRegistrationRequest) (pluginapi.ManagementRegistrationResponse, error) {
	p.mu.Lock()
	p.resourceBasePath = strings.TrimSpace(req.ResourceBasePath)
	p.mu.Unlock()
	inst, err := p.current()
	if err != nil {
		return pluginapi.ManagementRegistrationResponse{}, err
	}
	return inst.auth.RegisterManagement(ctx, req)
}

func (p *plugin) HandleManagement(ctx context.Context, req pluginapi.ManagementRequest) (pluginapi.ManagementResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ManagementResponse{}, err
	}
	return inst.auth.HandleManagement(ctx, req)
}

func (p *plugin) Execute(ctx context.Context, req pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	return inst.executor.Execute(ctx, req)
}

func (p *plugin) ExecuteStream(ctx context.Context, req pluginapi.ExecutorRequest) (pluginapi.ExecutorStreamResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ExecutorStreamResponse{}, err
	}
	return inst.executor.ExecuteStream(ctx, req)
}

func (p *plugin) CountTokens(ctx context.Context, req pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ExecutorResponse{}, err
	}
	return inst.executor.CountTokens(ctx, req)
}

func (p *plugin) HttpRequest(ctx context.Context, req pluginapi.ExecutorHTTPRequest) (pluginapi.ExecutorHTTPResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.ExecutorHTTPResponse{}, err
	}
	return inst.executor.HttpRequest(ctx, req)
}

func (p *plugin) DescribeQuota(ctx context.Context, req pluginapi.QuotaDescribeRequest) (pluginapi.QuotaDescribeResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.QuotaDescribeResponse{}, err
	}
	return inst.quota.DescribeQuota(ctx, req)
}

func (p *plugin) FetchQuota(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.QuotaFetchResponse{}, err
	}
	return inst.quota.FetchQuota(ctx, req)
}

func (p *plugin) ResetQuota(ctx context.Context, req pluginapi.QuotaResetRequest) (pluginapi.QuotaResetResponse, error) {
	inst, err := p.current()
	if err != nil {
		return pluginapi.QuotaResetResponse{}, err
	}
	return inst.quota.ResetQuota(ctx, req)
}

func (p *plugin) HandleUsage(ctx context.Context, record pluginapi.UsageRecord) {
	p.mu.RLock()
	inst := p.inst
	p.mu.RUnlock()
	if inst == nil {
		return
	}
	inst.quota.HandleUsage(ctx, record)
}

// QuotaIdentifier satisfies neither SDK interface directly; plugin implements
// Identifier() for both the executor and quota provider.
var _ pluginapi.AuthProvider = (*plugin)(nil)
var _ pluginapi.ManagementAPI = (*plugin)(nil)
var _ pluginapi.ManagementHandler = (*plugin)(nil)
var _ pluginapi.ModelRegistrar = (*plugin)(nil)
var _ pluginapi.ModelProvider = (*plugin)(nil)
var _ pluginapi.ProviderExecutor = (*plugin)(nil)
var _ pluginapi.QuotaProvider = (*plugin)(nil)
var _ pluginapi.UsagePlugin = (*plugin)(nil)
