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
Провайдер и executor: `qwen`; namespace моделей: `qwencloud`. Инференс по API-ключу; OAuth аккаунта опционален для официальных лимитов Token Plan.

ID плагина в релизах и магазине: `qwencloud-apikey` (ID `qwencloud` уже занят).

## Скриншоты

| Поставщики AI · OAuth вход | Форма подключения |
| --- | --- |
| <img src="docs/screenshots/oauth-login-ru.jpg" alt="Поставщики AI OAuth вход"> | <img src="docs/screenshots/login-form-ru.jpg" alt="Форма подключения"> |

<img src="docs/screenshots/auth-files-quota-ru.jpg" width="700" alt="Auth Files и официальная квота Token Plan">

## Возможности

- **Инференс по API-ключу**: PAYG (`sk-`, `sk-ws-`) и Token Plan (`sk-sp-`); браузерное OAuth-приложение не требуется.
- **Страница подключения в AI Providers**: отдаётся самим CLIProxyAPI по
  `/v0/resource/plugins/qwencloud-apikey/login`; работает и локально, и через удалённый UI.
- **Официальные эндпоинты автоматически**: `sk-sp-*` → Token Plan; `sk-*` / `sk-ws-*` → региональный DashScope; регион и свой `base_url` поддерживаются.
- **Полный живой каталог моделей**: `GET <base_url>/models` с API-ключом для Token Plan и PAYG, метаданные Token Plan из публичного cs-data каталога, last-good кеш и статический fallback.
- **Reasoning**: нормализация thinking-полей; `reasoning_content` сохраняется в JSON и SSE.
- **Официальные лимиты Token Plan (опционально OAuth)**: на странице входа можно выбрать источник — QwenCloud (device flow) или Alibaba Cloud (OAuth authorization code + PKCE с callback URL) — и подтянуть официальные лимиты Token Plan и время сброса.
- **Локальный fallback**: счётчики запросов/токенов по auth в Quota Management и опциональные настроенные лимиты.
- **Безопасные ошибки**: ошибки upstream без утечки тел ответов.

## Требования

- Go 1.26.11+, CGO, C-компилятор.
- CLIProxyAPI v8.0.62+ (ABI с v8.0.49).
- Релизы: Linux `amd64`, `arm64`.

## Сборка и установка

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwencloud-apikey.so .
```

Скопируйте `qwencloud-apikey.so` в каталог плагинов CLIProxyAPI (`plugins/`) и включите:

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

Ключ `plugins.configs` должен совпадать с именем файла без `.so`.

## Подключение аккаунта

1. Откройте Management UI CLIProxyAPI → **AI Providers**.
2. Нажмите **QwenCloud / Alibaba Cloud**.
3. Нажмите **Open link** — страница API-ключа отдаётся самим CLIProxyAPI на том же origin,
   поэтому работает через удалённое подключение или проброс портов.
4. Вставьте API-ключ:
   - `sk-sp-...` — Token Plan;
   - `sk-...` / `sk-ws-...` — PAYG.
   Можно задать регион, edition (`PERSONAL` / `TEAM`), метку и свой base URL.
5. Опционально: в блоке **Official Token Plan limits** выберите источник квоты:
   - **QwenCloud** — нажмите **Connect QwenCloud account**, подтвердите device-flow ссылку и дождитесь **Connected**;
   - **Alibaba Cloud** — выберите site (`international` или `domestic`), нажмите **Open Alibaba Cloud login**, войдите, скопируйте полный callback URL (`http://127.0.0.1:12345/oauth/callback?...`) и вставьте в **Callback URL**, затем нажмите **Complete Alibaba Cloud login**.
6. Нажмите **Save & Finish**.

Страница сохраняет credential через Management API. Если в браузере нет сохранённого
management-ключа CLIProxyAPI, страница попросит его один раз.

Выбор endpoint:

| Ключ | Тариф | Endpoint по умолчанию |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; остальные → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

Workspace-домен Alibaba Cloud можно указать в custom base URL:
`https://<workspace-id>.<region>.maas.aliyuncs.com/compatible-mode/v1`.
Alibaba Cloud Token Plan:
`https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`.

## Ручные auth-файлы

Auth-файлы используют `type: qwen` (старый `type: qwencloud` тоже парсится):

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

Доп. поля: `base_url`, `excluded_models`, `quota_limits`, `enable_thinking`,
`reasoning_effort`, `thinking_budget`, `preserve_thinking`, `proxy_url`,
`weight`, `priority`. Привязка OAuth-аккаунта (официальные лимиты) сохраняет
`oauth_access_token`, `oauth_refresh_token`, `oauth_expires_at`,
`oauth_client_id`, `oauth_provider` (`qwencloud` или `alibaba`), `oauth_site`
(`domestic` или `international`), `email`, `aliyun_id`.

Явный `plan_type` должен совпадать с префиксом ключа, если не задан `base_url`.

## Конфигурация плагина

Поля в `plugins.configs.qwencloud-apikey`:

| Поле | По умолчанию | Описание |
| --- | --- | --- |
| `enabled` | `true` | Включение провайдера. |
| `priority` | от хоста | Принимается из конфига хоста. |
| `region` | `ap-southeast-1` | Регион по умолчанию. |
| `payg_base_url` | пусто (auto по региону) | Переопределение PAYG URL; поддерживает `{region}`. |
| `token_plan_base_url` | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` | Базовый URL Token Plan. |
| `token_plan_catalog_url` | cs-data endpoint | Публичный каталог Token Plan для метаданных и fallback. |
| `payg_models_url` | пусто | Необязательный URL списка PAYG-моделей; пусто → `<base_url>/models`. Поддерживает `{region}`. |
| `refresh_ttl` | `10m` | TTL кеша каталога моделей. |
| `fetch_timeout` | `15s` | Таймаут запроса каталога. |
| `static_fallback` | `true` | Статический каталог при сбое живого. |
| `excluded_models` | `[]` | Глобальные glob-исключения. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Локальный учёт и Quota Provider. |
| `quota.cache_ttl` | `60s` | TTL кеша квоты. |
| `quota.limits` | `{}` | Локальные лимиты для `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | не задано | Дефолты: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Неизвестные поля отклоняются. URL должны быть HTTPS, кроме loopback HTTP.

## Модели

Модели доступны как `qwencloud/<model>` (например `qwencloud/qwen3.8-max`).
Перед upstream-запросом снимается один префикс `qwencloud/`.

- Token Plan: живой `GET <base_url>/models` с API-ключом; метаданные из публичного
  `listTokenPlanModels`; fallback на каталог, затем статический список.
- PAYG: живой `GET <base_url>/models` с API-ключом; опциональный `payg_models_url`;
  fallback на статический каталог.
- `PERSONAL` исключает Team-only статические модели.
- `excluded_models` и `model_overrides` применяются к обоим тарифам.

## Reasoning

- `reasoning_effort` и `thinking_budget` взаимоисключаются; `enable_thinking` выставляется согласованно.
- `effort: none` выключает thinking, кроме thinking-only моделей, где явное отключение удаляется.
- Явный `enable_thinking:false` сильнее дефолтов и effort; явный effort/budget сильнее дефолтного `enable_thinking:false`.
- Уровни reasoning соответствуют официальному каталогу QwenCloud Codex, включая `max`: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`; `deepseek-v4.1-flash-1214`/`deepseek-v4.1-flash`/`deepseek-v4.1-flash-1017` → `low`/`high`/`max`; `deepseek-v4-pro` → `high`/`max`; `glm-5.3`/`glm-5.2`/`qwen3.7-max` → `low`/`medium`/`high`/`xhigh`.
- В стриминг добавляется `stream_options.include_usage:true`, если отсутствует.
- В ответах `model` переписывается на `qwencloud/<model>`; `reasoning_content` и SSE-фрейминг сохраняются.

## Квоты

- **Официальные лимиты Token Plan (опционально OAuth)**:
  - **QwenCloud**: официальный CLI device flow; плагин обменивает OAuth-токен на CLI access token
    и читает подписку, тариф, оставшиеся дни и usage за 5 часов / неделю / месяц со временем сброса
    из cs-data эндпоинтов QwenCloud.
  - **Alibaba Cloud**: Aliyun OAuth authorization code + PKCE (domestic или international site) с
    вставкой callback URL в форму; плагин обменивает его на STS, получает CLI access token через
    ACS3-HMAC-SHA256 и читает usage Token Plan (`per*Percentage` / `per*ResetTime`) из console
    gateway Bailian.
- **Локальный fallback**: без OAuth, при истёкшем токене или ошибке официального запроса плагин
  показывает локальную статистику процесса: счётчики запросов/токенов по auth, опциональные buckets
  `quota.limits`, фиксированные 5-часовые блоки UTC, день UTC, неделя UTC с понедельника, месяц UTC.
  Неуспешные вызовы учитываются как запрос с нулём токенов. Счётчики сбрасываются при перезапуске
  или перезагрузке плагина.
- OAuth-токены хранятся в auth-файле. При истечении токена привяжите аккаунт заново.
- Сейчас официальные лимиты рассчитаны только на Token Plan; PAYG биллинг/usage не запрашивается.

## Магазин плагинов

Версия: `0.5.3` (тег `v0.5.3`).

Ассеты GitHub Release:

```text
qwencloud-apikey_0.5.3_linux_amd64.zip
qwencloud-apikey_0.5.3_linux_arm64.zip
checksums.txt
```

В корне zip — `qwencloud-apikey.so`; `checksums.txt` в формате `sha256sum`.
Workflow `.github/workflows/release.yml` запускается по тегу `v*`.

Локальная упаковка: `./scripts/build-release.sh 0.5.3`.

Свой источник магазина (работает сразу):

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Официальный магазин: опубликуйте GitHub release, форкните
`router-for-me/CLIProxyAPI-Plugins-Store`, добавьте запись из `registry.json`
в массив `plugins` и откройте PR с URL репозитория, тегом `v0.5.3` и ссылками на ассеты.

## Проверка

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
