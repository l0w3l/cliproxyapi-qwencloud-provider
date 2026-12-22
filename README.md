# QwenCloud / Alibaba Cloud Provider for CLIProxyAPI v8

English | [Русский](README.ru.md)

Provider plugin for QwenCloud and Alibaba Cloud Model Studio (Bailian), with
Token Plan and PAYG API keys. Provider, executor and model namespace: `qwencloud`.

Release/store plugin ID: `qwencloud-apikey` (the `qwencloud` ID is already used
in the official CLIProxyAPI plugin store).

## Features

- **AI Providers connect flow**: local `127.0.0.1` login page for API keys; no browser OAuth app required.
- **Automatic official endpoints**: `sk-sp-*` → Token Plan endpoint, `sk-*` / `sk-ws-*` → regional DashScope endpoint; region and custom base URL supported.
- **Official Token Plan quota**: optional QwenCloud account device-flow link; shows tier, remaining days, 5-hour / weekly / monthly usage and reset times in Quota Management.
- **Live model catalog**: Token Plan cs-data catalog (`listTokenPlanModels`) with edition and capability filters, cached and falling back to static data; PAYG optional live URL + static fallback.
- **Reasoning support**: normalized thinking fields; `reasoning_content` preserved in JSON and SSE.
- **Safe errors**: upstream failures mapped without leaking response bodies.

## Requirements

- Go 1.26.11+, CGO, C compiler.
- CLIProxyAPI v8.0.62+ (v8.0.49+ ABI; v8.0.62+ for credential-scoped 429 errors).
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

1. Open CLIProxyAPI Management UI → **AI Providers** (or **Login Providers**).
2. Click **QwenCloud / Alibaba Cloud (Token Plan)**.
3. Paste the API key:
   - `sk-sp-...` — Token Plan;
   - `sk-...` / `sk-ws-...` — PAYG.
   The official endpoint is selected automatically; region, edition (`PERSONAL` / `TEAM`), label and optional custom base URL can be set.
4. Optional: click **Connect account for quota**, approve the device login, and wait for **Connected**.
5. Click **Save & Finish**. The auth appears in Auth Files and models become available as `qwencloud/<model>`.

Example endpoint preview (Singapore, Token Plan):
`https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`.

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

Auth files still work and use `type: qwencloud`:

```json
{
  "type": "qwencloud",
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
`weight`, `priority`. Login-created files also store optional
`oauth_access_token`, `oauth_refresh_token`, `oauth_expires_at`,
`oauth_client_id`, `email`, `aliyun_id` for official quota.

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
| `token_plan_catalog_url` | cs-data endpoint | Token Plan model catalog URL. |
| `payg_models_url` | empty | Optional PAYG model-list URL; supports `{region}`. |
| `refresh_ttl` | `10m` | Model catalog cache TTL. |
| `fetch_timeout` | `15s` | Catalog fetch timeout. |
| `static_fallback` | `true` | Use static catalog on live-fetch failure. |
| `excluded_models` | `[]` | Global glob exclusions. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Enable Quota Provider. |
| `quota.cache_ttl` | `60s` | Quota response cache TTL. |
| `quota.limits` | `{}` | Local fallback limits for `5h`, `daily`, `weekly`, `monthly`. |
| `thinking.*` | unset | Defaults: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Unknown fields are rejected. URLs must be HTTPS except loopback HTTP.

## Models

Models are exposed as `qwencloud/<model>` (for example `qwencloud/qwen3.8-max`).
One leading `qwencloud/` prefix is removed before the upstream request.

- Token Plan: live cs-data catalog with pagination, success checks, `TG` filter, edition filter, cache and last-good/static fallback.
- PAYG: live list when `payg_models_url` is set; otherwise static catalog.
- `PERSONAL` excludes Team-only models.
- `excluded_models` and `model_overrides` apply to both plans.

## Reasoning

- `reasoning_effort` and `thinking_budget` are mutually exclusive; `enable_thinking` is set consistently.
- `effort: none` disables thinking, except thinking-only models where explicit disable is stripped.
- Explicit request `enable_thinking:false` wins over defaults and effort; explicit effort/budget wins over a default `enable_thinking:false`.
- Effort aliases: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`.
- Streaming requests get `stream_options.include_usage:true` when missing.
- Response `model` is rewritten to `qwencloud/<model>`; `reasoning_content` and SSE framing are preserved.

## Quotas

- **Official Token Plan quota** (login page → Connect account): subscription/tier, remaining days, and 5-hour / weekly / monthly usage from QwenCloud cs-data endpoints, using `GenerateCLIAccessToken` and the stored device-flow token.
- **Local fallback** (no account linked, expired token, or official fetch failure): per-auth request/token counters and configured `quota.limits`, in fixed UTC `5h` blocks, UTC day, UTC week (Monday), UTC month.
- Official quota bars use canonical `5h`, `weekly`, `monthly` windows; local stats live in memory and reset on restart or plugin reload.

## Plugin store

Version: `0.2.0` (tag `v0.2.0`).

Release assets required by the store installer:

```text
qwencloud-apikey_0.2.0_linux_amd64.zip
qwencloud-apikey_0.2.0_linux_arm64.zip
checksums.txt
```

Each zip contains `qwencloud-apikey.so` at its root; `checksums.txt` uses
`sha256sum` format. Tag `v*` triggers `.github/workflows/release.yml`.

Local packaging: `./scripts/build-release.sh 0.2.0` (or with explicit targets).

Custom store source (immediate):

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Official store submission: publish the GitHub release, fork
`router-for-me/CLIProxyAPI-Plugins-Store`, add the entry from `registry.json`
to its `plugins` array, and open a PR with the repository URL, tag `v0.2.0`,
and asset links.

## Tests

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
