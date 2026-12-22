package main

import (
	"context"
	"sync"

	providerkit "github.com/TogetherWeOwn/cliproxy-provider-kit"
	"github.com/TogetherWeOwn/cliproxy-provider-kit/cabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func main() {}

func init() {
	if err := cabi.Export(makePlugin); err != nil {
		panic("cannot install qwencloud plugin factory")
	}
}

type instance struct {
	cfg      *config
	models   *modelsProvider
	executor *qwenExecutor
	quota    *quotaProvider
}

type plugin struct {
	mu   sync.RWMutex
	inst *instance
}

func (p *plugin) current() (*instance, error) {
	p.mu.RLock()
	inst := p.inst
	p.mu.RUnlock()
	if inst == nil {
		return nil, &pluginabi.Error{Code: "not_ready", Message: "QwenCloud plugin is not configured", HTTPStatus: 503}
	}
	return inst, nil
}

func makePlugin(host providerkit.Caller) (*providerkit.Runtime, error) {
	p := &plugin{}
	def := providerkit.Definition{
		Metadata: pluginapi.Metadata{
			Name:             providerID,
			Version:          providerVersion,
			Author:           "l0w3l",
			GitHubRepository: "https://github.com/l0w3l/cliproxyapi-qwencloud-provider",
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
			p.mu.Lock()
			p.inst = next
			p.mu.Unlock()
			return nil
		},
		ConfigEquivalent: configsEquivalent,
		Capabilities: pluginapi.Capabilities{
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
var _ pluginapi.ModelRegistrar = (*plugin)(nil)
var _ pluginapi.ModelProvider = (*plugin)(nil)
var _ pluginapi.ProviderExecutor = (*plugin)(nil)
var _ pluginapi.QuotaProvider = (*plugin)(nil)
var _ pluginapi.UsagePlugin = (*plugin)(nil)
