# QwenCloud / Alibaba Cloud Provider для CLIProxyAPI v8

[English](README.md) | Русский

Плагин для QwenCloud и Alibaba Cloud Model Studio (Bailian) с ключами Token Plan
и PAYG. Провайдер, executor и namespace моделей: `qwencloud`.

ID плагина в релизах и магазине: `qwencloud-apikey` (ID `qwencloud` уже занят).

## Возможности

- **Подключение в AI Providers**: локальная страница входа на `127.0.0.1` для API-ключа.
- **Официальные эндпоинты автоматически**: `sk-sp-*` → Token Plan, `sk-*` / `sk-ws-*` → региональный DashScope; регион и свой `base_url` поддерживаются.
- **Официальная квота Token Plan**: опциональная привязка аккаунта QwenCloud через device flow; в Quota Management показываются тариф, оставшиеся дни, usage за 5 часов / неделю / месяц и время сброса.
- **Живой каталог моделей**: Token Plan cs-data (`listTokenPlanModels`) с фильтрами edition и capabilities, кешем и статическим fallback; PAYG — опциональный живой URL + статический fallback.
- **Reasoning**: нормализация thinking-полей; `reasoning_content` сохраняется в JSON и SSE.
- **Безопасные ошибки**: ошибки upstream без утечки тел ответов.

## Требования

- Go 1.26.11+, CGO, C-компилятор.
- CLIProxyAPI v8.0.62+ (ABI с v8.0.49; для credential-scoped 429 нужен v8.0.62+).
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

1. Откройте Management UI CLIProxyAPI → **AI Providers** (или **Login Providers**).
2. Нажмите **QwenCloud / Alibaba Cloud (Token Plan)**.
3. Вставьте API-ключ:
   - `sk-sp-...` — Token Plan;
   - `sk-...` / `sk-ws-...` — PAYG.
   Официальный endpoint выбирается автоматически; можно задать регион, edition (`PERSONAL` / `TEAM`), метку и свой base URL.
4. Опционально: **Connect account for quota** → подтвердите вход по ссылке → дождитесь **Connected**.
5. Нажмите **Save & Finish**. Auth появится в Auth Files, модели — как `qwencloud/<model>`.

Пример endpoint (Singapore, Token Plan):
`https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`.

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

Auth-файлы с `type: qwencloud` по-прежнему работают:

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

Доп. поля: `base_url`, `excluded_models`, `quota_limits`, `enable_thinking`,
`reasoning_effort`, `thinking_budget`, `preserve_thinking`, `proxy_url`,
`weight`, `priority`. Файлы из AI Providers также хранят
`oauth_access_token`, `oauth_refresh_token`, `oauth_expires_at`,
`oauth_client_id`, `email`, `aliyun_id` для официальной квоты.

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
| `token_plan_catalog_url` | cs-data endpoint | URL каталога моделей Token Plan. |
| `payg_models_url` | пусто | Необязательный URL списка PAYG-моделей; поддерживает `{region}`. |
| `refresh_ttl` | `10m` | TTL кеша каталога моделей. |
| `fetch_timeout` | `15s` | Таймаут запроса каталога. |
| `static_fallback` | `true` | Статический каталог при сбое живого. |
| `excluded_models` | `[]` | Глобальные glob-исключения. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Включение Quota Provider. |
| `quota.cache_ttl` | `60s` | TTL кеша квоты. |
| `quota.limits` | `{}` | Локальные лимиты fallback для `5h`, `daily`, `weekly`, `monthly`. |
| `thinking.*` | не задано | Дефолты: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Неизвестные поля отклоняются. URL должны быть HTTPS, кроме loopback HTTP.

## Модели

Модели доступны как `qwencloud/<model>` (например, `qwencloud/qwen3.8-max`).
Перед upstream-запросом снимается один префикс `qwencloud/`.

- Token Plan: живой каталог cs-data с пагинацией, проверкой успеха, фильтрами `TG` и edition, кешем и fallback на last-good/статический список.
- PAYG: живой список при заданном `payg_models_url`, иначе статический каталог.
- `PERSONAL` исключает Team-only модели.
- `excluded_models` и `model_overrides` применяются к обоим тарифам.

## Reasoning

- `reasoning_effort` и `thinking_budget` взаимоисключаются; `enable_thinking` выставляется согласованно.
- `effort: none` выключает thinking, кроме thinking-only моделей, где явное отключение удаляется.
- Явный `enable_thinking:false` сильнее дефолтов и effort; явный effort/budget сильнее дефолтного `enable_thinking:false`.
- Алиасы: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`.
- В стриминг добавляется `stream_options.include_usage:true`, если отсутствует.
- В ответах `model` переписывается на `qwencloud/<model>`; `reasoning_content` и SSE-фрейминг сохраняются.

## Квоты

- **Официальная квота Token Plan** (страница входа → Connect account): тариф, оставшиеся дни и usage за 5 часов / неделю / месяц из cs-data QwenCloud через `GenerateCLIAccessToken` и сохранённый device-flow токен.
- **Локальный fallback** (аккаунт не привязан, токен истёк или официальный запрос не удался): счётчики запросов/токенов по auth и `quota.limits`, окна UTC `5h`, день, неделя с понедельника, месяц.
- Официальные окна используют `5h`, `weekly`, `monthly`; локальная статистика живёт в памяти и сбрасывается при перезапуске/перезагрузке плагина.

## Магазин плагинов

Версия: `0.2.0` (тег `v0.2.0`).

Ассеты GitHub Release:

```text
qwencloud-apikey_0.2.0_linux_amd64.zip
qwencloud-apikey_0.2.0_linux_arm64.zip
checksums.txt
```

В корне zip — `qwencloud-apikey.so`; `checksums.txt` в формате `sha256sum`.
Workflow `.github/workflows/release.yml` запускается по тегу `v*`.

Локальная упаковка: `./scripts/build-release.sh 0.2.0`.

Свой источник магазина (работает сразу):

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Официальный магазин: опубликуйте GitHub release, форкните
`router-for-me/CLIProxyAPI-Plugins-Store`, добавьте запись из `registry.json`
в массив `plugins` и откройте PR с URL репозитория, тегом `v0.2.0` и ссылками на ассеты.

## Проверка

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
