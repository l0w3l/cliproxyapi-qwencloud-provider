# QwenCloud / Alibaba Cloud Provider for CLIProxyAPI v8

[![Release](https://img.shields.io/github/v/release/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=7c5cff)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/releases)
[![Release workflow](https://img.shields.io/github/actions/workflow/status/l0w3l/cliproxyapi-qwencloud-provider/release.yml?style=flat-square&label=release)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/actions/workflows/release.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/blob/main/go.mod)
[![CLIProxyAPI v8](https://img.shields.io/badge/CLIProxyAPI-v8-7c5cff?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![License](https://img.shields.io/github/license/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](LICENSE)

English | [Русский](README.ru.md)

API-key provider for QwenCloud and Alibaba Cloud Model Studio (Bailian).

- Plugin ID: `qwen-alibaba`
- Provider / executor: `qwen`
- Model namespace: `qwencloud/<model>`

Inference uses an API key. OAuth is optional and only unlocks official Token Plan limits.

| AI Providers · OAuth Login | Connect form |
| --- | --- |
| <img src="docs/screenshots/oauth-login-en.jpg" alt="AI Providers OAuth Login"> | <img src="docs/screenshots/login-form-en.jpg" alt="Connect form"> |

<img src="docs/screenshots/auth-files-quota-en.jpg" width="700" alt="Auth Files and Token Plan quota">

## Install in CLIProxyAPI

### From the Plugins Store

1. Open CLIProxyAPI Management UI → **Plugins** → **Store**.
2. Find **Qwen/Alibaba Cloud** (`qwen-alibaba`) and click **Install**.
3. Enable the plugin and restart CLIProxyAPI if prompted.

The official store source is built in:

```text
https://raw.githubusercontent.com/router-for-me/CLIProxyAPI-Plugins-Store/main/registry.json
```

To install from this repository's registry directly:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Then refresh **Plugins → Store** and install `qwen-alibaba`.

### Manual install

Requirements: Go 1.26.11+, CGO, C compiler; CLIProxyAPI v8.0.62+ (ABI v8.0.49+).

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwen-alibaba.so .
```

Copy `qwen-alibaba.so` to the CLIProxyAPI plugins directory and add to `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    qwen-alibaba:
      enabled: true
      region: ap-southeast-1
```

The `plugins.configs` key must match the library filename without `.so`.

## Connect an account

1. Open Management UI → **AI Providers** → **QwenCloud / Alibaba Cloud**.
2. Paste an API key: `sk-sp-...` for Token Plan, `sk-...` / `sk-ws-...` for PAYG.
3. Optionally set region, edition (`PERSONAL` / `TEAM`), custom base URL, and Token Plan quota source:
   - **QwenCloud** — device flow;
   - **Alibaba Cloud** — OAuth + PKCE; paste the redirected callback URL.
4. Click **Save & Finish**.

Endpoints are selected automatically:

| Key | Plan | Default endpoint |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; other → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

## Configuration

Fields under `plugins.configs.qwen-alibaba`:

| Field | Default | Description |
| --- | --- | --- |
| `enabled` | `true` | Enable plugin. |
| `region` | `ap-southeast-1` | Default region. |
| `payg_base_url` | auto | PAYG URL override; supports `{region}`. |
| `token_plan_base_url` | official endpoint | Token Plan base URL. |
| `payg_models_url` | empty | PAYG `/models` URL override; supports `{region}`. |
| `public_base_url` | auto | External Management UI base URL for login links; auto-detected from browser requests when unset. |
| `refresh_ttl` | `10m` | Model cache TTL. |
| `fetch_timeout` | `15s` | Catalog fetch timeout. |
| `static_fallback` | `true` | Static catalog when live discovery fails. |
| `excluded_models` | `[]` | Glob exclusions. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Local accounting and Quota Provider. |
| `quota.limits` | `{}` | Local limits for `5h`, `daily`, `weekly`, `monthly`. |
| `thinking.*` | unset | `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Manual auth files use `type: qwen` (legacy `type: qwencloud` is accepted) with `api_key`,
optional `base_url`, `region`, `edition`, `plan_type`, `excluded_models`, `quota_limits`.

## Models and quotas

- Token Plan and PAYG models are discovered from `<base_url>/models`; `PERSONAL` excludes Team-only models.
- Models are exposed as `qwencloud/<model>`; the prefix is removed before the upstream request.
- Reasoning levels follow the QwenCloud catalog, including `max`; `reasoning_content` is preserved in JSON and SSE.
- Official Token Plan limits are available through optional QwenCloud or Alibaba Cloud OAuth; local usage is the fallback.
- When QwenCloud OAuth expires, API-key inference keeps working and the credential card shows **Sign-in required** with a reconnect button; re-login keeps the stored API key and routing settings and only refreshes OAuth. Alibaba Cloud OAuth refreshes automatically with its refresh token.
- PAYG billing is not queried.

## Release

Version `1.0.7` (tag `v1.0.7`) ships full-platform zips: Darwin `amd64`/`arm64`
(`qwen-alibaba.dylib`), Linux `amd64`/`arm64` (`qwen-alibaba.so`), and Windows
`amd64`/`arm64` (`qwen-alibaba.dll`), plus `checksums.txt`.
Tags `v*` trigger `.github/workflows/release.yml`.

## Development

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
