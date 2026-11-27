# GoShort — обзор возможностей, API, метрик, логирования и MCP

> Одна страница для администратора и разработчика. Русский язык — язык по умолчанию
> для веб-интерфейса, сообщений API и MCP-описаний.

## 1. Что это

GoShort — самостоятельно размещаемый сокращатель ссылок на Go. В одном бинарнике:
HTTP API, редиректы, веб-админка, личный кабинет, CLI, MCP-сервер, Prometheus-метрики
и структурированные логи. По умолчанию используется **SQLite без CGO**
(`modernc.org/sqlite`), **кэш отключён**, **link previews включены**, а
**самостоятельная регистрация отключена**.

## 2. Возможности

| Возможность | По умолчанию | Где менять |
|---|---|---|
| Хранилище SQLite (pure Go, `CGO_ENABLED=0`) | включено | `storage.driver`, `storage.sqlite_path` |
| Кэш | `none` | `cache.driver` (`none`, `memory`, `redis`) |
| Link previews (title + description) | **включены** | админка → Настройки, `features.link_previews_enabled` |
| Самостоятельная регистрация | **отключена** | админка → Настройки, `features.registration_enabled` |
| Код редиректа | **302** | у каждой ссылки: 301, 302, 307, 308 |
| Пароль на ссылку | нет | API, CLI, MCP, админка |
| Срок жизни ссылки | бессрочно | `expires_in`: `1h`, `7d`, `30d`, `365d`, `0` |
| Язык интерфейса | русский | `features.language` (`ru`) |
| API-авторизация | выключена (пустой ключ) | `auth.api_key` |
| Rate limit API | выключен | `rate_limit.enabled` |
| Google Safe Browsing | выключен (fail-open) | `security.safe_browsing_api_key` |

Дополнительно:

- Генерация кодов на Sqids (без коллизий) и пользовательские alias.
- Админ-панель: обзор, ссылки, пользователи, настройки, справка.
- Личный кабинет: пользователь видит и меняет только свои ссылки.
- Парольные ссылки: HTML-форма для браузера, заголовок `X-Link-Password` для API.
- QR-коды PNG/JPEG/SVG, пакетное создание до 50 ссылок.
- MCP: 7 инструментов, 3 ресурса, 2 промпта; stdio и Streamable HTTP.
- Мягкое удаление? Нет — удаление необратимо; истёкшие ссылки вычищаются фоновой задачей.
- Проверка приватных/локальных IP при создании ссылок и загрузке previews (SSRF).

## 3. Быстрый старт

```bash
# 1. Сборка без CGO
CGO_ENABLED=0 go build -o goshort ./cmd/server

# 2. Запуск (по умолчанию SQLite в ./data/goshort.db, кэш none)
./goshort

# 3. Открыть админку
# http://localhost:8080/admin
```

Первый администратор создаётся при старте из `[admin]`. Если пароль не задан,
на первом запуске используется **`admin@goshort.local` / `admin`**; в лог пишется
предупреждение. Смените пароль сразу: **Настройки → Сменить пароль**.
Пароль из `[admin].password` применяется только при создании аккаунта, чтобы
перезапуск не отменял смену пароля в интерфейсе.

Вход:

- `/login` — вход администратора и пользователя;
- `/register` — регистрация (работает только при включённом переключателе);
- `/admin` — админка (роль `admin`);
- `/dashboard` — «Мои ссылки» (любая активная роль).

## 4. Админ-панель

| Раздел | Что делает |
|---|---|
| Обзор | ссылки, переходы, пользователи, активные сессии, последние ссылки, быстрое создание |
| Ссылки | создание, список, пагинация, изменение кода редиректа, срока и пароля, удаление |
| Пользователи | создание, роли, включение/отключение, сброс пароля, удаление (кроме себя и последнего админа) |
| Настройки | регистрация, link previews, код редиректа по умолчанию, срок по умолчанию, название, язык, смена пароля |
| Справка | эта же памятка внутри панели |

Настройки хранятся в таблице `settings` и применяются **сразу**, без перезапуска.
Конфигурация из `goshort.toml` задаёт только начальные значения для новых установок.

## 5. API

Базовый префикс: `/api/v1`. Формат — JSON. Ошибки:

```json
{"error":{"code":"invalid_url","message":"Некорректный URL"}}
```

| Метод | Путь | Доступ | Описание |
|---|---|---|---|
| `POST` | `/api/v1/urls` | `X-API-Key`* | Создать ссылку |
| `POST` | `/api/v1/urls/batch` | `X-API-Key`* | До 50 ссылок за вызов |
| `GET` | `/api/v1/urls` | `X-API-Key`* | Список, `?page=1&per_page=20` |
| `GET` | `/api/v1/urls/{code}` | `X-API-Key`* | Детали ссылки |
| `PATCH` | `/api/v1/urls/{code}` | `X-API-Key`* | Срок, редирект, пароль |
| `DELETE` | `/api/v1/urls/{code}` | `X-API-Key`* | Удалить |
| `GET` | `/api/v1/urls/{code}/qr` | публично | QR: `?format=png\|jpeg\|svg&size=256` |
| `POST` | `/api/v1/urls/public` | публично, 5/мин | Лендинг; срок 30 дней, honeypot |
| `GET` | `/{code}` | публично | Редирект 301/302/307/308 или форма пароля |
| `POST` | `/{code}/unlock` | публично, 20/мин | Проверка пароля ссылки, cookie |
| `GET` | `/health` | публично | `{"status":"ok"}` |
| `GET` | `/metrics` | публично | Prometheus |
| `GET` | `/docs` | публично | Scalar UI + OpenAPI |
| `GET` | `/docs/openapi.yaml` | публично | Спецификация |
| `*` | `/mcp` | `X-API-Key`* | MCP Streamable HTTP |

\* Если `auth.api_key` пуст, проверка ключа отключена.

### 5.1 Создание

```bash
curl -X POST http://localhost:8080/api/v1/urls \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your-key" \
  -d '{
    "url": "https://example.com/very/long/path",
    "custom_alias": "my-link",
    "expires_in": "30d",
    "redirect_status": 302,
    "password": "secret"
  }'
```

| Поле | Тип | Обязательно | Описание |
|---|---|---|---|
| `url` | string | да | http/https, до 2048 символов, без приватных IP |
| `custom_alias` | string | нет | 3–30 символов: латиница, цифры, дефис внутри |
| `expires_in` | string | нет | `1h`…`365d`; `0` или пусто — бессрочно (если нет default) |
| `redirect_status` | int | нет | 301, 302, 307, 308; по умолчанию из настроек (302) |
| `password` | string | нет | 4–128 символов, защита ссылки |

Ответ `201`:

```json
{
  "short_code": "my-link",
  "short_url": "http://localhost:8080/my-link",
  "original_url": "https://example.com/very/long/path",
  "expires_at": "2026-12-22T12:00:00Z",
  "created_at": "2026-11-22T12:00:00Z",
  "redirect_status": 302,
  "password_protected": true
}
```

### 5.2 Обновление

```bash
curl -X PATCH http://localhost:8080/api/v1/urls/my-link \
  -H "Content-Type: application/json" \
  -H "X-API-Key: your-key" \
  -d '{"expires_in":"0","redirect_status":301,"password":""}'
```

- `expires_in`: `"0"` убирает срок; отсутствие поля — не менять.
- `redirect_status`: 301/302/307/308; отсутствие — не менять.
- `password`: `""` убирает пароль; отсутствие — не менять.

### 5.3 Парольные ссылки

1. Браузер: `GET /{code}` → `401` и HTML-форма; `POST /{code}/unlock` с полем
   `password` → cookie `goshort_unlock_<code>` на 1 час → редирект.
2. API-клиент: передавайте `X-Link-Password: <пароль>` при каждом `GET /{code}`.
   Запрос с `Accept: application/json` без пароля получает
   `401 {"code":"password_required"}`.

### 5.4 Коды ошибок

`invalid_url`, `invalid_alias`, `alias_taken`, `reserved_path`, `invalid_expires`,
`invalid_redirect_status`, `invalid_password`, `not_found`, `expired`,
`password_required`, `unauthorized`, `rate_limited`,
`batch_empty`, `batch_too_large`, `unsafe_url`, `internal_error`.

## 6. Метрики Prometheus

Эндпоинт `/metrics` (без авторизации; закрывайте на reverse proxy).

| Метрика | Тип | Метки | Смысл |
|---|---|---|---|
| `goshort_http_requests_total` | counter | `method`, `path`, `status` | все HTTP-запросы |
| `goshort_http_request_duration_seconds` | histogram | `method`, `path` | длительность |
| `goshort_urls_created_total` | counter | `type` (`generated`/`custom`) | созданные ссылки |
| `goshort_redirects_total` | counter | `status` (`301/302/307/308/404/410`) | редиректы |
| `goshort_password_redirects_total` | counter | `result` (`prompt/success/failure`) | парольные ссылки |
| `goshort_admin_logins_total` | counter | `result` | входы, регистрация, выход |

`path` — шаблон маршрута, поэтому кардинальность не растёт от коротких кодов.

## 7. Логирование

`log/slog`, формат `json` или `text`, уровень `debug|info|warn|error`.
Для каждого HTTP-запроса (кроме `/health`, `/metrics`, `/docs`) пишутся:

- `method`, `path`, `status`, `duration_ms`;
- `remote_addr`, `user_agent` (обрезается до 100 символов);
- сообщение выбирается по статусу: `info`, `warn`, `error`.

Админка дополнительно логирует входы, создание/изменение/удаление ссылок,
изменения настроек и действия с пользователями. Пароли, cookie и API-ключи
в логи не попадают.

```toml
[logging]
level = "info"
format = "json"
```

Пример:

```json
{"time":"2026-11-22T12:00:00+04:00","level":"INFO","msg":"http-запрос","method":"GET","path":"/{code}","status":302,"duration_ms":1,"remote_addr":"203.0.113.7:5555","user_agent":"Mozilla/5.0"}
```

## 8. MCP

Два транспорта:

- **stdio**: `goshort --mcp` — для Claude Code / Claude Desktop / Cursor;
- **Streamable HTTP**: `/mcp` на том же порту, что REST; при заданном
  `auth.api_key` требуется `X-API-Key`.

| Инструменты | Ресурсы | Промпты |
|---|---|---|
| `shorten_url` — создать (alias, expires_in, redirect_status, password) | `goshort://stats/summary` | `shorten_and_share` |
| `list_urls` — список | `goshort://urls/{code}` | `batch_shorten` |
| `get_url_stats` — статистика | `goshort://urls/{code}/qr` | |
| `delete_url` — удалить | | |
| `lookup_url` — исходный URL | | |
| `batch_shorten_urls` — до 50 | | |
| `update_url` — срок, редирект, пароль | | |

Пример `.mcp.json`:

```json
{
  "mcpServers": {
    "goshort": {
      "command": "goshort",
      "args": ["--mcp"],
      "env": { "GOSHORT_API_KEY": "your-key" }
    }
  }
}
```

## 9. CLI

```bash
goshort-cli shorten https://example.com --alias my-link --expires 30d \
  --redirect-status 301 --password secret
goshort-cli list
goshort-cli stats my-link
goshort-cli update my-link --expires 0 --redirect-status 302 --remove-password
goshort-cli delete my-link
```

Конфигурация: `~/.goshort.toml`, переменные `GOSHORT_SERVER_URL`,
`GOSHORT_API_KEY`, флаги `--server`, `--api-key`, `--json`.

## 10. Конфигурация (по умолчанию)

```toml
[server]
port = 8080
base_url = "http://localhost:8080"

[storage]
driver = "sqlite"
sqlite_path = "./data/goshort.db"

[cache]
driver = "none"

[auth]
api_key = ""

[admin]
email = "admin@goshort.local"
password = ""          # только первый запуск; "" => "admin"
session_ttl = "720h"

[features]
registration_enabled = false
link_previews_enabled = true
default_redirect_status = 302
default_expiry = "0"
language = "ru"
site_name = "GoShort"

[rate_limit]
enabled = false
requests_per_minute = 60
```

Переопределение через env: `GOSHORT_FEATURES_LINK_PREVIEWS_ENABLED=false`,
`GOSHORT_ADMIN_PASSWORD=...`, `GOSHORT_STORAGE_SQLITE_PATH=...` и т. д.

## 11. Безопасность

- Приватные, loopback и link-local IP блокируются при создании ссылок и previews.
- Пароли аккаунтов и ссылок: PBKDF2-HMAC-SHA256, 210 000 итераций, случайная соль.
- Парольные cookie подписаны HMAC и привязаны к коду и хешу пароля.
- Сессии: случайный 256-битный токен, в БД — только SHA-256 хеш; cookie `HttpOnly`,
  `SameSite=Lax`, `Secure` при https.
- CSRF-токен на всех изменяющих формах админки.
- Постоянное сравнение API-ключей и CSRF-токенов.
- Rate limit на публичное создание (5/мин), пароль (20/мин), вход и регистрацию (10/мин).
- SQL только через параметризованные запросы sqlc.
- Google Safe Browsing (опционально) работает fail-open.

## 12. Структура и миграции

```
cmd/server, cmd/cli
internal/
  admin/      — русская админка и личный кабинет
  api/        — Chi, middleware, редиректы, QR
  auth/       — аккаунты, роли, сессии
  settings/   — настройки из админки
  shortener/  — бизнес-логика ссылок
  storage/    — SQLite (modernc, без CGO)
  cache/      — none / memory / redis
  mcp/        — MCP-инструменты, ресурсы, промпты
  preview/    — link previews с SSRF-защитой
db/migrations — goose, применяются при старте
```

Миграция `003_admin_auth_and_link_options.sql` добавляет `redirect_status`,
`password_hash`, `owner_id`, а также таблицы `users`, `sessions`, `settings`.
Она применяется автоматически и идемпотентно.
