# QwenCloud / Alibaba Cloud Provider для CLIProxyAPI v8

[![Release](https://img.shields.io/github/v/release/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=7c5cff)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/releases)
[![Release workflow](https://img.shields.io/github/actions/workflow/status/l0w3l/cliproxyapi-qwencloud-provider/release.yml?style=flat-square&label=release)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/actions/workflows/release.yml)
[![Stars](https://img.shields.io/github/stars/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=ff6b00)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/stargazers)
[![Issues](https://img.shields.io/github/issues/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/issues)
[![Go Version](https://img.shields.io/github/go-mod/go-version/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/blob/main/go.mod)
[![CLIProxyAPI v8](https://img.shields.io/badge/CLIProxyAPI-v8-7c5cff?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![License](https://img.shields.io/github/license/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](LICENSE)

[English](README.md) | Русский

API-key плагин для QwenCloud и Alibaba Cloud Model Studio (Bailian).

- ID плагина: `qwen-alibaba`
- Провайдер / executor: `qwen`
- Namespace моделей: `qwencloud`

Инференс всегда по API-ключу. OAuth опционален и нужен только для официальных лимитов Token Plan.

## Скриншоты

| Поставщики AI · OAuth вход | Форма подключения |
| --- | --- |
| <img src="docs/screenshots/oauth-login-ru.jpg" alt="Поставщики AI OAuth вход"> | <img src="docs/screenshots/login-form-ru.jpg" alt="Форма подключения"> |

<img src="docs/screenshots/auth-files-quota-ru.jpg" width="700" alt="Auth Files и официальная квота Token Plan">

## Возможности

- API-ключи PAYG (`sk-`, `sk-ws-`) и Token Plan (`sk-sp-`) с автоматическим выбором endpoint и региона.
- Страница подключения в AI Providers по адресу `/v0/resource/plugins/qwen-alibaba/login` (EN/RU/中文).
- Живой каталог `/models`, метаданные Token Plan, last-good кеш и статический fallback.
- Нормализация reasoning effort/budget, официальные уровни включая `max`, `reasoning_content` сохраняется в JSON и SSE.
- Официальные лимиты Token Plan через QwenCloud device flow или Alibaba Cloud OAuth + PKCE; локальный учёт как fallback.

## Установка

### Магазин плагинов

ID в магазине: `qwen-alibaba`.

Свой источник магазина:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

### Вручную

Требования: Go 1.26.11+, CGO, C-компилятор; CLIProxyAPI v8.0.62+ (ABI v8.0.49+).

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwen-alibaba.so .
```

Скопируйте `qwen-alibaba.so` в каталог плагинов CLIProxyAPI и включите:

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

Ключ `plugins.configs` должен совпадать с именем файла без `.so`.

## Подключение

1. Откройте Management UI CLIProxyAPI → **AI Providers** → **QwenCloud / Alibaba Cloud**.
2. Вставьте API-ключ: `sk-sp-...` для Token Plan, `sk-...` / `sk-ws-...` для PAYG.
3. Опционально: регион, edition (`PERSONAL` / `TEAM`), метка, custom base URL и источник квоты:
   - **QwenCloud** — device flow;
   - **Alibaba Cloud** — вход и вставка полного callback URL (`http://127.0.0.1:12345/oauth/callback?...`).
4. Нажмите **Save & Finish**.

Выбор endpoint:

| Ключ | Тариф | Endpoint по умолчанию |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; остальные → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

## Конфигурация

Поля в `plugins.configs.qwen-alibaba`:

| Поле | По умолчанию | Описание |
| --- | --- | --- |
| `enabled` | `true` | Включение провайдера. |
| `priority` | от хоста | Принимается из конфига хоста. |
| `region` | `ap-southeast-1` | Регион по умолчанию. |
| `payg_base_url` | auto по региону | Переопределение PAYG URL; поддерживает `{region}`. |
| `token_plan_base_url` | официальный Token Plan endpoint | Базовый URL Token Plan. |
| `token_plan_catalog_url` | cs-data endpoint | Публичный каталог метаданных Token Plan. |
| `payg_models_url` | пусто | URL списка PAYG-моделей; пусто → `<base_url>/models`. Поддерживает `{region}`. |
| `refresh_ttl` | `10m` | TTL кеша каталога. |
| `fetch_timeout` | `15s` | Таймаут запроса каталога. |
| `static_fallback` | `true` | Статический каталог при сбое живого. |
| `excluded_models` | `[]` | Глобальные glob-исключения. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Локальный учёт и Quota Provider. |
| `quota.cache_ttl` | `60s` | TTL кеша квоты. |
| `quota.limits` | `{}` | Лимиты для `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | не задано | Дефолты: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Неизвестные поля отклоняются. URL должны быть HTTPS, кроме loopback HTTP.

### Ручной auth-файл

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

`type: qwencloud` поддерживается как legacy. Доп. поля: `base_url`, `excluded_models`,
`quota_limits`, `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`,
`proxy_url`, `weight`, `priority`. OAuth сохраняет `oauth_access_token`,
`oauth_refresh_token`, `oauth_expires_at`, `oauth_client_id`, `oauth_provider`
(`qwencloud` / `alibaba`), `oauth_site` (`domestic` / `international`), `email`, `aliyun_id`.

## Модели и reasoning

Модели доступны как `qwencloud/<model>` (например `qwencloud/qwen3.8-max`); один префикс
`qwencloud/` снимается перед upstream-запросом.

- Token Plan: живой `GET <base_url>/models`; метаданные из `listTokenPlanModels`; fallback на каталог, затем статический список.
- PAYG: живой `GET <base_url>/models` или `payg_models_url`; fallback на статический список.
- `PERSONAL` исключает Team-only статические модели; `excluded_models` и `model_overrides` применяются к обоим тарифам.
- Уровни reasoning соответствуют официальному каталогу QwenCloud, включая `max`: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`; `deepseek-v4.1-flash-1214`, `deepseek-v4.1-flash-1017` → `low`/`high`/`max`; `deepseek-v4-pro` → `high`/`max`; `glm-5.3`, `glm-5.2`, `qwen3.7-max` → `low`/`medium`/`high`/`xhigh`.
- `reasoning_effort` и `thinking_budget` взаимоисключаются; `effort: none` выключает thinking там, где поддерживается.
- В стриминг добавляется `stream_options.include_usage:true`, если отсутствует; `model` в ответе переписывается на `qwencloud/<model>`.

## Квоты

- **Официальные лимиты Token Plan (опционально OAuth)**:
  - QwenCloud: CLI device flow и cs-data endpoints.
  - Alibaba Cloud: OAuth authorization code + PKCE, STS + CLI access token, console gateway Bailian.
- **Локальный fallback**: счётчики запросов/токенов по auth, опциональные buckets `quota.limits`, окна UTC 5h/day/week/month. Сбрасываются при перезапуске или перезагрузке плагина.
- OAuth-токены хранятся в auth-файле; при истечении привяжите аккаунт заново.
- Официальные лимиты только для Token Plan; PAYG биллинг/usage не запрашивается.

## Релиз

Текущая версия: `1.0.0` (тег `v1.0.0`).

```text
qwen-alibaba_1.0.0_linux_amd64.zip
qwen-alibaba_1.0.0_linux_arm64.zip
checksums.txt
```

В корне zip — `qwen-alibaba.so`; `checksums.txt` в формате `sha256sum`.
Тег `v*` запускает `.github/workflows/release.yml`.

Локальная упаковка: `./scripts/build-release.sh 1.0.0`.

## Проверка

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
