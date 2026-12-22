# QwenCloud API Key Provider для CLIProxyAPI v8

[English](README.md) | Русский

Плагин для API-ключей QwenCloud и Alibaba Cloud Model Studio (Bailian).
Провайдер, executor и namespace моделей: `qwencloud`. OAuth и вход через браузер не используются.

ID плагина в релизах и магазине: `qwencloud-apikey` (ID `qwencloud` уже занят в официальном магазине CLIProxyAPI).

## Возможности

- Ключи PAYG (`sk-`, `sk-ws-`) и Token Plan (`sk-sp-`), регионы, произвольный `base_url`.
- Живой каталог Token Plan со статическим fallback; PAYG — опциональный живой список + статический fallback.
- Нормализация reasoning; сохранение `reasoning_content` в JSON и SSE.
- Локальный учёт запросов/токенов в Quota Management.
- Безопасная классификация ошибок upstream без утечки тел ответов.

## Требования

- Go 1.26.11+, CGO, C-компилятор.
- CLIProxyAPI v8.0.62+ (ABI с v8.0.49; для credential-scoped 429 нужен v8.0.62+).
- Релизные сборки: Linux `amd64`, `arm64`.

## Сборка

```bash
CGO_ENABLED=1 go build -trimpath -buildmode=c-shared -o qwencloud-apikey.so .
```

Скопируйте `qwencloud-apikey.so` в каталог плагинов CLIProxyAPI и включите его.
Ключ в `plugins.configs` должен совпадать с именем файла без `.so`.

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

## Auth-файлы

Файлы кладутся в `auth-dir` CLIProxyAPI (например, `~/.cli-proxy-api/`).
`type` всегда `qwencloud`, в том числе для доменов Alibaba Cloud.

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

Эндпоинты Alibaba Cloud:

- Beijing: `https://dashscope.aliyuncs.com/compatible-mode/v1`
- Singapore: `https://dashscope-intl.aliyuncs.com/compatible-mode/v1`
- US (Virginia): `https://dashscope-us.aliyuncs.com/compatible-mode/v1`
- Hong Kong: `https://cn-hongkong.dashscope.aliyuncs.com/compatible-mode/v1`
- Workspace: `https://<workspace-id>.<region>.maas.aliyuncs.com/compatible-mode/v1`
- Token Plan: `https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1`

По умолчанию:

- PAYG: `https://{region}.maas.qwencloudapi.com/compatible-mode/v1`
- Token Plan: `https://token-plan.maas.qwencloudapi.com/compatible-mode/v1`

### Поля auth-файла

| Поле | Описание |
| --- | --- |
| `api_key` | Обязательный ключ. |
| `plan_type` | `auto` (по умолчанию), `token_plan`, `payg`. `sk-sp-` → Token Plan. |
| `region` | Регион; по умолчанию из конфига плагина. |
| `base_url` | Переопределение endpoint (HTTPS; HTTP только для loopback). Можно с `/chat/completions`. |
| `edition` | `PERSONAL` (по умолчанию) или `TEAM` для Token Plan. |
| `label` | Отображаемая метка. |
| `excluded_models` | Массив glob-масок или строка через запятую. |
| `quota_limits` | Локальные лимиты: `{"daily":{"requests":100,"tokens":1000000}}`. |
| `enable_thinking` | Значение по умолчанию для запросов без поля. |
| `reasoning_effort` | `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`. |
| `thinking_budget` | Положительное целое; несовместимо с `reasoning_effort`. |
| `preserve_thinking` | Значение по умолчанию для `preserve_thinking`. |
| `weight`, `priority`, `proxy_url` | Стандартные поля маршрутизации CLIProxyAPI. |

Явный `plan_type` должен совпадать с префиксом ключа, если не задан `base_url`.
`sk-sp-` по умолчанию Token Plan; `sk-` и `sk-ws-` — PAYG.

## Конфигурация плагина

Поля в `plugins.configs.qwencloud-apikey`:

| Поле | По умолчанию | Описание |
| --- | --- | --- |
| `enabled` | `true` | Включение провайдера. |
| `priority` | от хоста | Принимается из конфига хоста. |
| `region` | `ap-southeast-1` | Регион по умолчанию. |
| `payg_base_url` | `https://{region}.maas.qwencloudapi.com/compatible-mode/v1` | Базовый URL PAYG; поддерживает `{region}`. |
| `token_plan_base_url` | `https://token-plan.maas.qwencloudapi.com/compatible-mode/v1` | Базовый URL Token Plan. |
| `token_plan_catalog_url` | cs-data endpoint | URL каталога Token Plan. |
| `payg_models_url` | пусто | Необязательный URL списка PAYG-моделей; поддерживает `{region}`. |
| `refresh_ttl` | `10m` | TTL кеша каталога моделей. |
| `fetch_timeout` | `15s` | Таймаут запроса каталога. |
| `static_fallback` | `true` | Статический каталог при сбое живого. |
| `excluded_models` | `[]` | Глобальные glob-исключения. |
| `model_overrides` | `{}` | `display_name`, `context_length`, `max_completion_tokens`. |
| `quota.enabled` | `true` | Локальный учёт и Quota Provider. |
| `quota.cache_ttl` | `60s` | TTL кеша квоты. |
| `quota.limits` | `{}` | Лимиты для `5h`, `daily`, `weekly`, `monthly` (`requests`, `tokens`). |
| `thinking.*` | не задано | Дефолты: `enable_thinking`, `reasoning_effort`, `thinking_budget`, `preserve_thinking`. |

Неизвестные поля отклоняются. URL должны быть HTTPS, кроме loopback HTTP.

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

## Модели

Модели доступны как `qwencloud/<model>` (например, `qwencloud/qwen3.8-max`).
Перед upstream-запросом снимается один префикс `qwencloud/`.

- Token Plan: каталог cs-data с пагинацией, проверкой успеха, фильтрами `TG` и edition, кеш на `refresh_ttl`; fallback на last-good, затем статический каталог.
- PAYG: живой список только при заданном `payg_models_url`; иначе статический каталог.
- `PERSONAL` исключает Team-only модели.
- `excluded_models` и `model_overrides` применяются к обоим тарифам.

## Reasoning

- `reasoning_effort` и `thinking_budget` взаимоисключаются; `enable_thinking` выставляется согласованно.
- `effort: none` выключает thinking, кроме thinking-only моделей, где явное отключение удаляется.
- Явный `enable_thinking:false` из запроса сильнее дефолтов и effort; явный effort/budget сильнее дефолтного `enable_thinking:false`.
- Алиасы effort: `qwen4-max` → `low`/`high`/`xhigh`; `qwen3.8-max` → `low`/`medium`/`xhigh`; `glm-5.4` → `low`/`high`/`max`.
- Для стриминга добавляется `stream_options.include_usage:true`, если отсутствует.
- В ответах `model` переписывается на `qwencloud/<model>`; `reasoning_content` и SSE-фрейминг сохраняются.

## Квоты

Quota Management показывает только локальную статистику процесса. Официальный
API квот для API-ключей не используется.

- Счётчики по auth ID (`AuthID`, затем `AuthIndex`).
- Окна: фиксированные 5-часовые блоки UTC, день UTC, неделя UTC с понедельника, месяц UTC.
- При заданных лимитах показываются buckets с остатком и временем сброса; без лимитов — только summary.
- Неуспешные вызовы учитываются как запрос с нулём токенов.
- Счётчики живут в памяти и сбрасываются при перезапуске или перезагрузке плагина.

## Публикация в магазине плагинов

Версия: `0.1.0` (`VERSION`, тег `v0.1.0`).

Ассеты GitHub Release, которые требует установщик магазина:

```text
qwencloud-apikey_0.1.0_linux_amd64.zip
qwencloud-apikey_0.1.0_linux_arm64.zip
checksums.txt
```

В корне каждого zip должен лежать `qwencloud-apikey.so`. `checksums.txt` в
формате `sha256sum`. Workflow `.github/workflows/release.yml` собирает ассеты
и создаёт релиз при пуше тега `v0.1.0`.

Локальная упаковка: `./scripts/build-release.sh 0.1.0` (или `./scripts/build-release.sh 0.1.0 linux/amd64 linux/arm64`).

Свой источник магазина (работает сразу): в репозитории есть `registry.json`.
Добавьте его в конфиг CLIProxyAPI:

```yaml
plugins:
  enabled: true
  store-sources:
    - "https://raw.githubusercontent.com/l0w3l/cliproxyapi-qwencloud-provider/main/registry.json"
```

Затем откройте магазин плагинов CLIProxyAPI и установите **QwenCloud API Key**.

Подача в официальный магазин:

1. Опубликуйте GitHub release `v0.1.0` с ассетами выше.
2. Сделайте fork `router-for-me/CLIProxyAPI-Plugins-Store`.
3. Добавьте запись из `registry.json` в массив `plugins` файла `registry.json` с учётом правил сортировки магазина.
4. Откройте PR с URL репозитория, тегом `v0.1.0` и ссылками на zip-ассеты и `checksums.txt`.

ID плагинов в магазине должны быть уникальными, поэтому используется `qwencloud-apikey`.

## Проверка

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
```
