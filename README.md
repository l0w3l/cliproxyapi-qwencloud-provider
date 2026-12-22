# QwenCloud API Key Provider for CLIProxyAPI v8

English | [Русский](README.ru.md)

API-key plugin for QwenCloud and Alibaba Cloud Model Studio (Bailian).
Provider, executor and model namespace: `qwencloud`. No OAuth or login flow.

Release and store plugin ID: `qwencloud-apikey` (the `qwencloud` ID is already
used in the official CLIProxyAPI plugin store).

## Features

- PAYG (`sk-`, `sk-ws-`) and Token Plan (`sk-sp-`) API keys, regions, custom base URLs.
- Token Plan live model catalog with static fallback; PAYG optional live discovery with static fallback.
- Reasoning parameter normalization; `reasoning_content` preserved in JSON and SSE.
- Local request/token accounting shown in Quota Management.
- Safe upstream error classification without leaking response bodies.

## Requirements

- Go 1.26.11+, CGO, C compiler.
- CLIProxyAPI v8.0.62+ (v8.0.49+ ABI; v8.0.62+ for credential-scoped 429 errors).
- Release builds: Linux `amd64`, `arm64`.

## Build

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwencloud-apikey.so .
```

Copy `qwencloud-apikey.so` to the CLIProxyAPI plugins directory and enable it.
The `plugins.configs` key must match the library filename without `.so`.

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    qwencloud-apikey:
      enabled: true
      priority: 1
      region: ap-southeast-1
```

## Auth files

Place files in CLIProxyAPI `auth-dir` (for example `~/.cli-proxy-api/`).
`type` is always `qwencloud`, including for Alibaba Cloud endpoints.

PAYG:

```json
{
  "type": "qwencloud",
  "auth_kind": "apikey",
  "api_key": "sk-...",
  "region": "ap-southeast-1",
  "label": "QwenCloud PAYG"
}
```

Token Plan:

```json
{
  "type": "qwencloud",
  "auth_kind": "apikey",
  "api_key": "sk-sp-...",
  "plan_type": "token_plan",
  "edition": "PERSONAL",
  "region": "ap-southeast-1",
  "label": "QwenCloud Token Plan"
}
```

Alibaba Cloud Model Studio:

```json
{
  "type": "qwencloud",
  "auth_kind": "apikey",
  "api_key": "sk-...",
  "base_url": "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
  "label": "Alibaba Cloud Model Studio"
}
```

Alibaba Cloud endpoints:

- Beijing: `https://dashscope.aliyuncs.com/compatible-mode/v1`
- Singapore: `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`
- US (Virginia): `https://dashscope-us.aliyuncs.com/compatible-mode/v1`
- Hong Kong: `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`
- Workspace domain: `https://<workspace-id>.<region>.maas.aliyuncs.com/compatible-mode/v1`
- Token Plan: `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`

Defaults:

- PAYG: `https://{region}.maas.qwencloudapi.com/compatible-mode/v1`
- Token Plan: `https://token-plan.maas.qwencloudapi.com/compatible-mode/v1`

### Auth fields

| Field | Description |
| --- | --- |
| `api_key` | Required. |
| `plan_type` | `auto` (default), `token_plan`, `payg`. `sk-sp-` implies Token Plan. |
| `region` | Region; defaults to plugin `region`. |
| `base_url` | Endpoint override (HTTPS; HTTP only for loopback). May include `/chat/completions`. |
| `edition` | `PERSONAL` (default) or `TEAM` for Token Plan. |
| `label` | Display label. |
| `excluded_models` | Glob array or comma-separated string. |
| `quota_limits` | Per-window local limits: `{"daily":{"requests":100,"tokens":1000000}}`. |
| `enable_thinking` | Default when absent in request. |
| `reasoning_effort` | `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`. |
| `thinking_budget` | Positive integer; mutually exclusive with `reasoning_effort`. |
| `preserve_thinking` | Forwarded `preserve_thinking` default. |
| `weight`, `priority`, `proxy_url` | Standard CLIProxyAPI routing fields. |

An explicit `plan_type` must match the key prefix unless `base_url` is set.
`sk-sp-` keys default to Token Plan; `sk-` and `sk-ws-` keys default to PAYG.

## Plugin config

Fields under `plugins.configs.qwencloud-apikey`:

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `true` | Enable provider. Host also reads it. |
| `priority` | host-owned | Accepted from host config. |
| `region` | `ap-southeast-1` | Default region. |
| `payg_base_url` | `https://{region}.maas.qwencloudapi.com/compatible-mode/v1` | PAYG base URL; supports `{region}`. |
| `token_plan_base_url` | `https://token-plan.maas.qwencloudapi.com/compatible-mode/v1` | Token Plan base URL. |
| `token_plan_catalog_url` | cs-data endpoint | Token Plan catalog URL. |
| `payg_models_url` | empty | Optional PAYG model-list URL; supports `{region}`. |
| `refresh_ttl` | `10m` | Model catalog cache TTL. |
| `fetch_timeout` | `15s` | Catalog fetch timeout. |
| `static_fallback` | `true` | Use static catalog on live-fetch failure. |
| `excluded_models` | `[]` | Global glob exclusions. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Enable local accounting and Quota Provider. |
| `quota.cache_ttl` | `60s` | Quota response cache TTL. |
| `quota.limits` | `{}` | Limits for `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | unset | Defaults: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Unknown fields are rejected. URLs must be HTTPS except loopback HTTP.

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    qwencloud-apikey:
      enabled: true
      priority: 1
      region: ap-southeast-1
      excluded_models: ["qwen3-vl-*"]
      model_overrides:
        qwen3.8-max:
          context_length: 1000000
      quota:
        cache_ttl: 30s
        limits:
          5h:
            requests: 200
          daily:
            tokens: 5000000
      thinking:
        preserve_thinking: true
```

## Models

Models are exposed as `qwencloud/<model>` (for example `qwencloud/qwen3.8-max`).
One leading `qwencloud/` prefix is removed before the upstream request.

- Token Plan: cs-data catalog with pagination, success checks, `TG` and edition filters, cached for `refresh_ttl`; falls back to last-good result, then static catalog.
- PAYG: live list only when `payg_models_url` is set; otherwise static catalog.
- `PERSONAL` edition excludes Team-only models.
- `excluded_models` and `model_overrides` apply to both plans.

## Reasoning

- `reasoning_effort` and `thinking_budget` are mutually exclusive; `enable_thinking` is set consistently.
- `effort: none` disables thinking, except on thinking-only models where explicit disable is stripped.
- Explicit request `enable_thinking:false` wins over defaults and effort; explicit effort/budget wins over a default `enable_thinking:false`.
- Effort aliases: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`.
- Streaming requests get `stream_options.include_usage:true` when missing.
- Response `model` is rewritten to `qwencloud/<model>`; `reasoning_content` and SSE framing are preserved.

## Quotas

Quota Management shows process-local usage only. No official API-key quota
endpoint is used.

- Counters are per auth ID (`AuthID`, falling back to `AuthIndex`).
- Windows: fixed UTC `5h` blocks, UTC day, UTC week starting Monday, UTC month.
- With configured limits, buckets show remaining fraction and reset time; without limits, only summary metrics.
- Failed calls count as a request with zero tokens.
- Counters live in memory and reset on restart or plugin reload.

## Plugin store

Version: `0.1.0` (`VERSION`, tag `v0.1.0`).

GitHub Release assets required by the store installer:

```text
qwencloud-apikey_0.1.0_linux_amd64.zip
qwencloud-apikey_0.1.0_linux_arm64.zip
checksums.txt
```

Each zip contains `qwencloud-apikey.so` at its root. `checksums.txt` uses
`sha256sum` format. The `.github/workflows/release.yml` workflow builds these
assets and creates the release when tag `v0.1.0` is pushed.

Local packaging: `./scripts/build-release.sh 0.1.0` (or `./scripts/build-release.sh 0.1.0 linux/amd64 linux/arm64`).

Custom store source (works immediately): this repository provides
`registry.json`. Add it in CLIProxyAPI config:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Then open the plugin store in CLIProxyAPI and install **QwenCloud API Key**.

Official store submission:

1. Publish GitHub release `v0.1.0` with the assets above.
2. Fork `router-for-me/CLIProxyAPI-Plugins-Store`.
3. Add the entry from `registry.json` to the `plugins` array in `registry.json`. Keep the store ordering rules.
4. Open a PR with repository URL, release tag `v0.1.0`, and links to the zip assets and `checksums.txt`.

The store requires unique plugin IDs, so this plugin uses `qwencloud-apikey`.

## Tests

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
