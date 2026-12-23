# QwenCloud / Alibaba Cloud Provider for CLIProxyAPI v8

[![Release](https://img.shields.io/github/v/release/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=7c5cff)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/releases)
[![Release workflow](https://img.shields.io/github/actions/workflow/status/l0w3l/cliproxyapi-qwencloud-provider/release.yml?style=flat-square&label=release)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/actions/workflows/release.yml)
[![Stars](https://img.shields.io/github/stars/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=ff6b00)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/stargazers)
[![Issues](https://img.shields.io/github/issues/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/issues)
[![Go Version](https://img.shields.io/github/go-mod/go-version/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/blob/main/go.mod)
[![CLIProxyAPI v8](https://img.shields.io/badge/CLIProxyAPI-v8-7c5cff?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![License](https://img.shields.io/github/license/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](LICENSE)

English | [Русский](README.ru.md)

API-key provider plugin for QwenCloud and Alibaba Cloud Model Studio (Bailian).
Provider and executor id: `qwen`; model namespace: `qwencloud`. Inference uses an API key; account OAuth is optional for official Token Plan limits.

Release/store plugin ID: `qwencloud-apikey` (the `qwencloud` ID is already used
in the official CLIProxyAPI plugin store).

## Screenshots

| AI Providers · OAuth Login | Connect form |
| --- | --- |
| <img src="docs/screenshots/oauth-login-en.jpg" alt="AI Providers OAuth Login"> | <img src="docs/screenshots/login-form-en.jpg" alt="Connect form"> |

<img src="docs/screenshots/auth-files-quota-en.jpg" width="700" alt="Auth Files and official Token Plan quota">

## Features

- **API key inference**: PAYG (`sk-`, `sk-ws-`) and Token Plan (`sk-sp-`) keys; no browser OAuth app required.
- **AI Providers connect page**: served by CLIProxyAPI itself at
  `/v0/resource/plugins/qwencloud-apikey/login`; works through local and remote Management UI.
- **Automatic official endpoints**: `sk-sp-*` → Token Plan endpoint; `sk-*` / `sk-ws-*` → regional DashScope endpoint; region and custom base URL supported.
- **Full live model catalog**: `GET <base_url>/models` with the API key for both Token Plan and PAYG, plus Token Plan metadata from the public cs-data catalog, last-good cache and static fallback.
- **Reasoning support**: normalized thinking fields; `reasoning_content` preserved in JSON and SSE.
- **Official Token Plan limits (optional OAuth)**: choose QwenCloud (device flow) or Alibaba Cloud (OAuth authorization code + PKCE with callback URL) in the login page to pull official Token Plan limits and reset times.
- **Local usage fallback**: per-auth request/token counters shown in Quota Management, with optional configured limits.
- **Safe errors**: upstream failures mapped without leaking response bodies.

## Requirements

- Go 1.26.11+, CGO, C compiler.
- CLIProxyAPI v8.0.62+ (v8.0.49+ ABI).
- Release builds: Linux `amd64`, `arm64`.

## Build and install

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwencloud-apikey.so .
```

Copy `qwencloud-apikey.so` to the CLIProxyAPI plugins directory (`plugins/` by
default) and enable it:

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

The `plugins.configs` key must match the library filename without `.so`.

## Connect an account

1. Open CLIProxyAPI Management UI → **AI Providers**.
2. Click **QwenCloud / Alibaba Cloud**.
3. Click **Open link** — the API-key page is served by CLIProxyAPI on the same origin,
   so it also works through a remote connection or port forward.
4. Paste the API key:
   - `sk-sp-...` — Token Plan;
   - `sk-...` / `sk-ws-...` — PAYG.
   Region, edition (`PERSONAL` / `TEAM`), label and optional custom base URL can be set.
5. Optional: in **Official Token Plan limits**, choose the quota source:
   - **QwenCloud** — click **Connect QwenCloud account**, approve the device-flow link, wait for **Connected**;
   - **Alibaba Cloud** — choose the site (`international` or `domestic`), click **Open Alibaba Cloud login**, sign in, copy the full redirected callback URL (`http://127.0.0.1:12345/oauth/callback?...`) and paste it into **Callback URL**, then click **Complete Alibaba Cloud login**.
6. Click **Save & Finish**.

The page saves the credential through the Management API. If the browser does not have
the remembered CLIProxyAPI management key, the page asks for it once.

Endpoint selection:

| Key | Plan | Default endpoint |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; other regions → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

Alibaba Cloud workspace domains can be set as custom base URL:
`https://<workspace-id>.<region>.maas.aliyuncs.com/compatible-mode/v1`.
Alibaba Cloud Token Plan:
`https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`.

## Manual auth files

Auth files use `type: qwen` (legacy `type: qwencloud` is also parsed):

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

Optional fields: `base_url`, `excluded_models`, `quota_limits`, `enable_thinking`,
`reasoning_effort`, `thinking_budget`, `preserve_thinking`, `proxy_url`,
`weight`, `priority`. Account OAuth linking (official limits) stores
`oauth_access_token`, `oauth_refresh_token`, `oauth_expires_at`,
`oauth_client_id`, `oauth_provider` (`qwencloud` or `alibaba`), `oauth_site`
(`domestic` or `international`), `email`, `aliyun_id`.

An explicit `plan_type` must match the key prefix unless `base_url` is set.

## Plugin config

Fields under `plugins.configs.qwencloud-apikey`:

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `true` | Enable provider. |
| `priority` | host-owned | Accepted from host config. |
| `region` | `ap-southeast-1` | Default region. |
| `payg_base_url` | empty (auto by region) | PAYG base URL override; supports `{region}`. |
| `token_plan_base_url` | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` | Token Plan base URL. |
| `token_plan_catalog_url` | cs-data endpoint | Public Token Plan catalog used for metadata and fallback. |
| `payg_models_url` | empty | Optional PAYG model-list URL override; empty uses `<base_url>/models`. Supports `{region}`. |
| `refresh_ttl` | `10m` | Model catalog cache TTL. |
| `fetch_timeout` | `15s` | Catalog fetch timeout. |
| `static_fallback` | `true` | Use static catalog on live-fetch failure. |
| `excluded_models` | `[]` | Global glob exclusions. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Enable local accounting and Quota Provider. |
| `quota.cache_ttl` | `60s` | Quota response cache TTL. |
| `quota.limits` | `{}` | Local limits for `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | unset | Defaults: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Unknown fields are rejected. URLs must be HTTPS except loopback HTTP.

## Models

Models are exposed as `qwencloud/<model>` (for example `qwencloud/qwen3.8-max`).
One leading `qwencloud/` prefix is removed before the upstream request.

- Token Plan: live `GET <base_url>/models` with the API key; metadata merged from the public
  `listTokenPlanModels` catalog; falls back to the catalog, then static catalog.
- PAYG: live `GET <base_url>/models` with the API key; optional `payg_models_url` override;
  falls back to static catalog.
- `PERSONAL` edition excludes Team-only static models.
- `excluded_models` and `model_overrides` apply to both plans.

## Reasoning

- `reasoning_effort` and `thinking_budget` are mutually exclusive; `enable_thinking` is set consistently.
- `effort: none` disables thinking, except on thinking-only models where explicit disable is stripped.
- Explicit request `enable_thinking:false` wins over defaults and effort; explicit effort/budget wins over a default `enable_thinking:false`.
- Reasoning levels follow the official QwenCloud Codex catalog, including `max`: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`; `deepseek-v4.1-flash-1214`/`deepseek-v4.1-flash`/`deepseek-v4.1-flash-1017` → `low`/`high`/`max`; `deepseek-v4-pro` → `high`/`max`; `glm-5.3`/`glm-5.2`/`qwen3.7-max` → `low`/`medium`/`high`/`xhigh`.
- Streaming requests get `stream_options.include_usage:true` when missing.
- Response `model` is rewritten to `qwencloud/<model>`; `reasoning_content` and SSE framing are preserved.

## Quotas

- **Official Token Plan limits (optional OAuth)**:
  - **QwenCloud**: official CLI device flow; the plugin exchanges the OAuth token for a CLI access
    token and reads subscription, tier, remaining days, and 5h / weekly / monthly usage with reset
    times from QwenCloud cs-data endpoints.
  - **Alibaba Cloud**: Aliyun OAuth authorization code + PKCE (domestic or international site),
    with the callback URL pasted into the form; the plugin exchanges it for STS, generates a CLI
    access token with ACS3-HMAC-SHA256, and reads Token Plan usage (`per*Percentage` / `per*ResetTime`)
    from the Bailian console gateway.
- **Local fallback**: without OAuth, with an expired OAuth token, or when the official request fails,
  the plugin shows process-local usage: per-auth request/token counters, optional `quota.limits`
  buckets, fixed UTC `5h` blocks, UTC day, UTC week (Monday), UTC month. Failed calls count as a
  request with zero tokens. Counters reset on restart or plugin reload.
- OAuth tokens are stored in the auth file. Reconnect the account when the token expires.
- Currently official limits target Token Plan; PAYG billing/usage is not queried.

## Plugin store

Version: `0.5.3` (tag `v0.5.3`).

Release assets required by the store installer:

```text
qwencloud-apikey_0.5.3_linux_amd64.zip
qwencloud-apikey_0.5.3_linux_arm64.zip
checksums.txt
```

Each zip contains `qwencloud-apikey.so` at its root; `checksums.txt` uses
`sha256sum` format. Tag `v*` triggers `.github/workflows/release.yml`.

Local packaging: `./scripts/build-release.sh 0.5.3` (or with explicit targets).

Custom store source (immediate):

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Official store submission: publish the GitHub release, fork
`router-for-me/CLIProxyAPI-Plugins-Store`, add the entry from `registry.json`
to its `plugins` array, and open a PR with the repository URL, tag `v0.5.3`,
and asset links.

## Tests

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
