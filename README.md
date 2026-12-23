# QwenCloud / Alibaba Cloud Provider for CLIProxyAPI v8

[![Release](https://img.shields.io/github/v/release/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=7c5cff)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/releases)
[![Release workflow](https://img.shields.io/github/actions/workflow/status/l0w3l/cliproxyapi-qwencloud-provider/release.yml?style=flat-square&label=release)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/actions/workflows/release.yml)
[![Stars](https://img.shields.io/github/stars/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=ff6b00)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/stargazers)
[![Issues](https://img.shields.io/github/issues/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/issues)
[![Go Version](https://img.shields.io/github/go-mod/go-version/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/blob/main/go.mod)
[![CLIProxyAPI v8](https://img.shields.io/badge/CLIProxyAPI-v8-7c5cff?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![License](https://img.shields.io/github/license/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](LICENSE)

English | [Русский](README.ru.md)

API-key provider for QwenCloud and Alibaba Cloud Model Studio (Bailian).

- Plugin ID: `qwen-alibaba`
- Provider / executor: `qwen`
- Model namespace: `qwencloud`

Inference always uses an API key. OAuth is optional and only unlocks official Token Plan limits.

## Screenshots

| AI Providers · OAuth Login | Connect form |
| --- | --- |
| <img src="docs/screenshots/oauth-login-en.jpg" alt="AI Providers OAuth Login"> | <img src="docs/screenshots/login-form-en.jpg" alt="Connect form"> |

<img src="docs/screenshots/auth-files-quota-en.jpg" width="700" alt="Auth Files and official Token Plan quota">

## Features

- PAYG (`sk-`, `sk-ws-`) and Token Plan (`sk-sp-`) API keys with automatic endpoints and regions.
- AI Providers connect page served by CLIProxyAPI at `/v0/resource/plugins/qwen-alibaba/login` (EN/RU/中文).
- Live `/models` discovery, Token Plan metadata, last-good cache and static fallback.
- Reasoning effort/budget normalization, official reasoning levels including `max`, `reasoning_content` preserved in JSON and SSE.
- Optional official Token Plan limits via QwenCloud device flow or Alibaba Cloud OAuth + PKCE; local usage fallback.

## Install

### Plugin store

Store ID: `qwen-alibaba`.

Custom store source:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

### Manual

Requirements: Go 1.26.11+, CGO, C compiler; CLIProxyAPI v8.0.62+ (ABI v8.0.49+).

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwen-alibaba.so .
```

Copy `qwen-alibaba.so` to the CLIProxyAPI plugins directory and enable it:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    qwen-alibaba:
      enabled: true
      priority: 1
      region: ap-southeast-1
```

The `plugins.configs` key must match the library filename without `.so`.

## Connect

1. Open CLIProxyAPI Management UI → **AI Providers** → **QwenCloud / Alibaba Cloud**.
2. Paste an API key: `sk-sp-...` for Token Plan, `sk-...` / `sk-ws-...` for PAYG.
3. Optional: set region, edition (`PERSONAL` / `TEAM`), label, custom base URL, and quota source:
   - **QwenCloud** — device flow;
   - **Alibaba Cloud** — sign in, paste the redirected callback URL (`http://127.0.0.1:12345/oauth/callback?...`).
4. Click **Save & Finish**.

Endpoint selection:

| Key | Plan | Default endpoint |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; other → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

## Configuration

Fields under `plugins.configs.qwen-alibaba`:

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `true` | Enable provider. |
| `priority` | host-owned | Accepted from host config. |
| `region` | `ap-southeast-1` | Default region. |
| `payg_base_url` | auto by region | PAYG base URL override; supports `{region}`. |
| `token_plan_base_url` | official Token Plan endpoint | Token Plan base URL. |
| `token_plan_catalog_url` | cs-data endpoint | Public Token Plan metadata catalog. |
| `payg_models_url` | empty | PAYG model-list URL; empty uses `<base_url>/models`. Supports `{region}`. |
| `refresh_ttl` | `10m` | Catalog cache TTL. |
| `fetch_timeout` | `15s` | Catalog fetch timeout. |
| `static_fallback` | `true` | Static catalog on live-fetch failure. |
| `excluded_models` | `[]` | Global glob exclusions. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Local accounting and Quota Provider. |
| `quota.cache_ttl` | `60s` | Quota cache TTL. |
| `quota.limits` | `{}` | Limits for `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | unset | Defaults: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Unknown fields are rejected. URLs must use HTTPS except loopback HTTP.

### Manual auth file

```json
{
  "type": "qwen",
  "auth_kind": "apikey",
  "api_key": "sk-sp-...",
  "plan_type": "auto",
  "region": "ap-southeast-1",
  "edition": "PERSONAL",
  "label": "QwenCloud Token Plan"
}
```

`type: qwencloud` is accepted as legacy. Optional fields: `base_url`, `excluded_models`,
`quota_limits`, `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`,
`proxy_url`, `weight`, `priority`. OAuth linking stores `oauth_access_token`,
`oauth_refresh_token`, `oauth_expires_at`, `oauth_client_id`, `oauth_provider`
(`qwencloud` / `alibaba`), `oauth_site` (`domestic` / `international`), `email`, `aliyun_id`.

## Models and reasoning

Models are exposed as `qwencloud/<model>` (for example `qwencloud/qwen3.8-max`); one leading
`qwencloud/` prefix is removed before the upstream request.

- Token Plan: live `GET <base_url>/models`; metadata merged from `listTokenPlanModels`; fallback to catalog, then static list.
- PAYG: live `GET <base_url>/models` or `payg_models_url`; fallback to static list.
- `PERSONAL` excludes Team-only static models; `excluded_models` and `model_overrides` apply to both plans.
- Reasoning levels follow the official QwenCloud catalog, including `max`: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`; `deepseek-v4.1-flash-1214`, `deepseek-v4.1-flash-1017` → `low`/`high`/`max`; `deepseek-v4-pro` → `high`/`max`; `glm-5.3`, `glm-5.2`, `qwen3.7-max` → `low`/`medium`/`high`/`xhigh`.
- `reasoning_effort` and `thinking_budget` are mutually exclusive; `effort: none` disables thinking where supported.
- Streaming requests get `stream_options.include_usage:true` when missing; response `model` is rewritten to `qwencloud/<model>`.

## Quotas

- **Official Token Plan limits (optional OAuth)**:
  - QwenCloud: CLI device flow and cs-data endpoints.
  - Alibaba Cloud: OAuth authorization code + PKCE, STS + CLI access token, Bailian console gateway.
- **Local fallback**: process-local per-auth request/token counters, optional `quota.limits` buckets, UTC 5h/day/week/month windows. Resets on restart or plugin reload.
- OAuth tokens are stored in the auth file; reconnect when expired.
- Official limits cover Token Plan only; PAYG billing/usage is not queried.

## Release

Current version: `1.0.0` (tag `v1.0.0`).

```text
qwen-alibaba_1.0.0_linux_amd64.zip
qwen-alibaba_1.0.0_linux_arm64.zip
checksums.txt
```

Each zip contains `qwen-alibaba.so` at its root; `checksums.txt` uses `sha256sum` format.
Tag `v*` triggers `.github/workflows/release.yml`.

Local packaging: `./scripts/build-release.sh 1.0.0`.

## Tests

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
