# QwenCloud / Alibaba Cloud Provider для CLIProxyAPI v8

[![Release](https://img.shields.io/github/v/release/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square&color=7c5cff)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/releases)
[![Release workflow](https://img.shields.io/github/actions/workflow/status/l0w3l/cliproxyapi-qwencloud-provider/release.yml?style=flat-square&label=release)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/actions/workflows/release.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](https://github.com/l0w3l/cliproxyapi-qwencloud-provider/blob/main/go.mod)
[![CLIProxyAPI v8](https://img.shields.io/badge/CLIProxyAPI-v8-7c5cff?style=flat-square)](https://github.com/router-for-me/CLIProxyAPI)
[![License](https://img.shields.io/github/license/l0w3l/cliproxyapi-qwencloud-provider?style=flat-square)](LICENSE)

[English](README.md) | Русский

API-key провайдер для QwenCloud и Alibaba Cloud Model Studio (Bailian).

- ID плагина: `qwen-alibaba`
- Провайдер / executor: `qwen`
- Namespace моделей: `qwencloud/<model>`

Инференс по API-ключу. OAuth опционален и нужен только для официальных лимитов Token Plan.

| Поставщики AI · OAuth вход | Форма подключения |
| --- | --- |
| <img src="docs/screenshots/oauth-login-ru.jpg" alt="Поставщики AI OAuth вход"> | <img src="docs/screenshots/login-form-ru.jpg" alt="Форма подключения"> |

<img src="docs/screenshots/auth-files-quota-ru.jpg" width="700" alt="Auth Files и квота Token Plan">

## Установка в CLIProxyAPI

### Из магазина плагинов

1. Откройте Management UI CLIProxyAPI → **Plugins** → **Store**.
2. Найдите **Qwen/Alibaba Cloud** (`qwen-alibaba`) и нажмите **Install**.
3. Включите плагин и перезапустите CLIProxyAPI, если потребуется.

Официальный источник магазина встроен:

```text
https://raw.githubusercontent.com/router-for-me/CLIProxyAPI-Plugins-Store/main/registry.json
```

Установка напрямую из реестра этого репозитория:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Затем обновите **Plugins → Store** и установите `qwen-alibaba`.

### Вручную

Требования: Go 1.26.11+, CGO, C-компилятор; CLIProxyAPI v8.0.62+ (ABI v8.0.49+).

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwen-alibaba.so .
```

Скопируйте `qwen-alibaba.so` в каталог плагинов CLIProxyAPI и добавьте в `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    qwen-alibaba:
      enabled: true
      region: ap-southeast-1
```

Ключ `plugins.configs` должен совпадать с именем файла без `.so`.

## Подключение аккаунта

1. Откройте Management UI → **AI Providers** → **QwenCloud / Alibaba Cloud**.
2. Вставьте API-ключ: `sk-sp-...` для Token Plan, `sk-...` / `sk-ws-...` для PAYG.
3. Опционально: регион, edition (`PERSONAL` / `TEAM`), custom base URL и источник лимитов Token Plan:
   - **QwenCloud** — device flow;
   - **Alibaba Cloud** — OAuth + PKCE; вставьте полный callback URL.
4. Нажмите **Save & Finish**.

Endpoint выбирается автоматически:

| Ключ | Тариф | Endpoint по умолчанию |
| --- | --- | --- |
| `sk-sp-*` | Token Plan | `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1` |
| `sk-*`, `sk-ws-*` | PAYG | `ap-southeast-1` → `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`; `cn-beijing` → `https://dashscope.aliyuncs.com/compatible-mode/v1`; `us-east-1` → `https://dashscope-us.aliyuncs.com/compatible-mode/v1`; `cn-hongkong` → `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`; остальные → `https://<region>.maas.qwencloudapi.com/compatible-mode/v1` |

## Конфигурация

Поля в `plugins.configs.qwen-alibaba`:

| Поле | По умолчанию | Описание |
| --- | --- | --- |
| `enabled` | `true` | Включение плагина. |
| `region` | `ap-southeast-1` | Регион по умолчанию. |
| `payg_base_url` | auto | Переопределение PAYG URL; поддерживает `{region}`. |
| `token_plan_base_url` | официальный endpoint | Базовый URL Token Plan. |
| `payg_models_url` | пусто | URL `/models` для PAYG; поддерживает `{region}`. |
| `public_base_url` | auto | Внешний base URL Management UI для ссылок входа; если пусто, определяется по запросам браузера. |
| `refresh_ttl` | `10m` | TTL кеша моделей. |
| `fetch_timeout` | `15s` | Таймаут запроса каталога. |
| `static_fallback` | `true` | Статический каталог при сбое живого. |
| `excluded_models` | `[]` | Glob-исключения. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Локальный учёт и Quota Provider. |
| `quota.limits` | `{}` | Локальные лимиты `5h`, `daily`, `weekly`, `monthly`. |
| `thinking.*` | не задано | `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Ручные auth-файлы используют `type: qwen` (legacy `type: qwencloud` поддерживается) с `api_key`,
опциональными `base_url`, `region`, `edition`, `plan_type`, `excluded_models`, `quota_limits`.

## Модели и лимиты

- Модели Token Plan и PAYG подтягиваются из `<base_url>/models`; `PERSONAL` исключает Team-only модели.
- Модели доступны как `qwencloud/<model>`; префикс снимается перед запросом к upstream.
- Уровни reasoning соответствуют каталогу QwenCloud, включая `max`; `reasoning_content` сохраняется в JSON и SSE.
- Официальные лимиты Token Plan доступны через опциональный OAuth QwenCloud или Alibaba Cloud; иначе используется локальный учёт.
- При истечении QwenCloud OAuth инференс по API-ключу продолжает работать, а в карточке credential появляется **Sign-in required** с кнопкой повторного входа; повторный вход сохраняет API-ключ и настройки маршрутизации и обновляет только OAuth. Alibaba Cloud OAuth обновляется автоматически по refresh token.
- PAYG биллинг не запрашивается.

## Релиз

Версия `1.0.6` (тег `v1.0.6`): архивы для всех платформ — Darwin `amd64`/`arm64`
(`qwen-alibaba.dylib`), Linux `amd64`/`arm64` (`qwen-alibaba.so`) и Windows
`amd64`/`arm64` (`qwen-alibaba.dll`), плюс `checksums.txt`.
Теги `v*` запускают `.github/workflows/release.yml`.

## Разработка

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
