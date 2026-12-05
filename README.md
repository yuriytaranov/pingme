# PingMe — Telegram Reminder Service

## Исходный запрос (чат)

**Пользователь:** хочу сделать простой сервис напоминаний: N раз в неделю, N раз в день, в год и другие варианты, разово. Это приложение в Telegram + бот-чат с напоминанием. На напоминании кнопка OK, при нажатии уведомление удаляется. Backend Go, frontend лёгкий, БД SQLite.

## Концепция

Telegram Mini App для управления, Telegram Bot для доставки. Один Go-процесс, одна SQLite, встроенный frontend. Слоган: Set. Remind. Done. Не нужны Redis, PostgreSQL, брокеры сообщений, Kubernetes, ORM или микросервисы.

![Архитектура](assets/architecture.png)

## Стек

- Go, net/http, REST + JSON, database/sql + modernc.org/sqlite.
- Svelte + TypeScript + Vite без SvelteKit; Node.js только при сборке.
- Telegram Mini Apps JS API, Telegram Bot API, long polling.
- Встроенный frontend через go:embed (пакет в каталоге web с доступом к dist).
- Caddy для HTTPS, Docker Compose или systemd.
- Собственный планировщик Go, SQLite как постоянное хранилище очереди.

## Расписания

| Тип | Пример |
|---|---|
| Разовое | 15 декабря в 18:00 |
| Каждые N минут | Каждые 30 минут |
| Каждые N часов | Каждые 3 часа |
| N раз в день | 09:00, 13:00, 19:00 |
| Каждые N дней | Раз в 3 дня в 10:00 |
| N раз в неделю | Пн, Ср, Пт |
| Каждые N недель | Раз в две недели |
| N раз в месяц | 1 и 15 числа |
| Каждые N месяцев | Раз в квартал |
| N раз в год | 1 января и 1 июля |
| Каждые N лет | Раз в два года |
| Рабочие дни | Пн–Пт |
| Выходные | Сб–Вс |

Дата начала, опциональная дата окончания, максимальное количество повторений, часовой пояс, временной диапазон, включение/выключение без удаления. Для N раз в день — указать конкретные часы или равномерно распределить внутри диапазона. Для N раз в неделю/месяц/год — выбрать календарные дни и время. Предпросмотр следующих пяти срабатываний.

## Интерфейс

![Макеты Mini App](assets/mini-app.png)

Четыре экрана: напоминания (активные, архив, переключатель), создание/редактирование (название, описание, расписание), история (выполненные и пропущенные), настройки (часовой пояс, язык, параметры уведомлений).

![Чат бота](assets/bot.png)

При OK: получить callback_query, проверить владельца, транзакционно отметить конкретное событие выполненным, answerCallbackQuery, deleteMessage. При повторном нажатии операция идемпотентна. Расписание не отменяется. Telegram ограничивает удаление сообщений 48 часами; если удаление невозможно, попробовать editMessageText с отметкой «Выполнено» и убрать клавиатуру. Если и это не удалось, сохранить подтверждение в БД. Проверить актуальные ограничения по https://core.telegram.org/bots/api#deletemessage.

Команды: /start — регистрация; /app — Mini App; /list — список; /settings — настройки; /help — справка.

## База данных

![Схема базы](assets/database.png)

- users: id INTEGER PK, telegram_id INTEGER UNIQUE, chat_id INTEGER, timezone TEXT, language TEXT, created_at INTEGER.
- reminders: id INTEGER PK, user_id INTEGER FK, title TEXT, description TEXT, schedule_type TEXT, schedule_config TEXT (JSON), timezone TEXT, start_at INTEGER, end_at INTEGER NULL, next_run_at INTEGER NULL, enabled BOOLEAN, created_at INTEGER, updated_at INTEGER.
- reminder_events: id INTEGER PK, reminder_id INTEGER FK, scheduled_at INTEGER, sent_at INTEGER NULL, acknowledged_at INTEGER NULL, message_id INTEGER NULL, status TEXT, attempts INTEGER, last_error TEXT NULL.

Правило расписания отдельно от экземпляра уведомления. Одно правило пить воду три раза в день создаёт три события ежедневно. Для надёжной доставки добавить next_attempt_at, при необходимости chat_id и состояние удаления; уникальность (reminder_id, scheduled_at). Продумать сохранение истории при удалении правила (например soft delete).

### Примеры schedule_config

```json
{"type":"daily","interval":1,"times":["09:00","13:00","19:00"]}
```
```json
{"type":"weekly","interval":1,"weekdays":[1,3,5],"times":["19:00"]}
```
```json
{"type":"monthly","interval":1,"days":[1,15],"times":["12:00"]}
```
```json
{"type":"interval","every":2,"unit":"hours","active_from":"09:00","active_to":"22:00"}
```
```json
{"type":"once","datetime":"2026-12-15T18:00:00+03:00"}
```

Дополнение для годового расписания: `{"type":"yearly","interval":1,"dates":[{"month":1,"day":1},{"month":7,"day":1}],"times":["09:00"]}`. ISO weekday 1=понедельник, 7=воскресенье. Явно задать правила для 29 февраля, 31 числа, DST и привязки интервала к start_at; тестировать. Все моменты хранить в UTC, календарное расписание считать в IANA timezone пользователя.

## Scheduler

![Планировщик](assets/scheduler.png)

Одна горутина проверяет каждые 5 секунд. В транзакции создаёт события и обновляет next_run_at. Отдельный цикл доставки читает сохранённые pending/retry события, вызывает Telegram вне SQL-транзакции, сохраняет результат. При простое по умолчанию отправлять последнее пропущенное событие, а не все накопившиеся. Разовое после генерации события больше не планировать. При 429 учитывать retry_after, временные ошибки — backoff, постоянные — failed. Дубли при неопределённом результате сетевого вызова нельзя полностью исключить. Перезапуск не должен терять очередь.

```sql
SELECT * FROM reminders WHERE enabled = 1 AND next_run_at <= unixepoch() ORDER BY next_run_at LIMIT 100;
CREATE INDEX idx_reminders_scheduler ON reminders(next_run_at) WHERE enabled = 1;
CREATE UNIQUE INDEX idx_event_unique ON reminder_events(reminder_id, scheduled_at);
PRAGMA journal_mode = WAL;
PRAGMA busy_timeout = 5000;
PRAGMA foreign_keys = ON;
PRAGMA synchronous = NORMAL;
```
Настройки соединений применять и к новым подключениям. Резервное копирование через SQLite backup API либо VACUUM INTO, не копировать только основной файл работающей WAL-БД.

## REST API

| Метод | Endpoint | Назначение |
|---|---|---|
| POST | /api/v1/auth/telegram | Авторизация |
| GET | /api/v1/reminders | Список |
| POST | /api/v1/reminders | Создание |
| GET | /api/v1/reminders/:id | Получение |
| PATCH | /api/v1/reminders/:id | Изменение |
| DELETE | /api/v1/reminders/:id | Удаление |
| POST | /api/v1/reminders/:id/enable | Включение |
| POST | /api/v1/reminders/:id/disable | Выключение |
| POST | /api/v1/reminders/:id/test | Тест |
| POST | /api/v1/schedule/preview | Предпросмотр |
| GET | /api/v1/events | История |
| GET | /api/v1/settings | Настройки |
| PATCH | /api/v1/settings | Изменение настроек |
| GET | /healthz | Проверка состояния |

## Структура проекта

```text
pingme/
├── cmd/pingme/main.go
├── internal/
│   ├── app/
│   ├── config/
│   ├── api/
│   ├── auth/
│   ├── bot/
│   ├── scheduler/
│   ├── schedule/
│   ├── reminder/
│   ├── delivery/
│   ├── storage/sqlite/
│   └── models/
├── migrations/001_init.sql
├── web/
│   ├── src/{components,pages,stores,api}/
│   ├── src/App.svelte
│   ├── dist/
│   ├── package.json
│   └── vite.config.ts
├── deploy/Caddyfile
├── data/pingme.db
├── Dockerfile
├── compose.yaml
├── Makefile
├── .env.example
├── go.mod
├── go.sum
└── README.md
```

## Безопасность

Telegram initData проверять сервером по официальному алгоритму HMAC-SHA256, проверять auth_date, не доверять initDataUnsafe. HTTPS, проверка принадлежности ресурсов и callback, rate limit, лимит напоминаний, секреты через окружение, резервные копии. Пользователь должен запустить бота/разрешить сообщения до получения напоминаний. Документация: https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app.

## Дополнительные функции (после базового MVP)

Высокий приоритет: отложить на 15 минут, тестовое уведомление, предпросмотр, история. Средний: дублирование, категории/метки, статистика, экспорт/импорт JSON, ссылки, повтор до OK. Низкий: создание текстом в боте, публичное API, CLI для агентов, совместные напоминания.

## Чек-лист разработки

### Backend
- [x] Инициализация Go-проекта
- [x] SQLite и миграции
- [x] Модели данных
- [x] CRUD напоминаний
- [x] REST API

### Планировщик
- [x] Расчёт расписания
- [x] Генерация событий
- [x] Пропущенные события
- [x] Повторные попытки
- [x] Тесты календарных расписаний

### Telegram Bot
- [x] Регистрация
- [x] Отправка
- [x] OK
- [x] Удаление сообщений
- [x] Открытие Mini App

### Frontend
- [x] Svelte + TypeScript + Vite
- [x] Авторизация
- [x] Список
- [x] Редактор
- [x] История и настройки

### Развёртывание
- [x] Встроить frontend
- [x] Dockerfile и Compose
- [x] HTTPS
- [x] Backup
- [x] Интеграционные тесты

## Быстрый старт и документация

- **Спецификация календарных повторов, DST и политики пропусков:** [`docs/SCHEDULING_SPEC.md`](docs/SCHEDULING_SPEC.md)
- **Инструкция локального запуска, бэкапов и production deploy (Docker Compose / systemd + Caddy):** [`docs/DEPLOY.md`](docs/DEPLOY.md)

```bash
# Запуск всех проверок (svelte-check, vite build, go test -race ./...) без реального Telegram-токена
make test

# Локальный запуск с dev-авторизацией в браузере (http://localhost:8080)
make dev

# Сборка единого бинарника со встроенным фронтендом и миграциями
make build

# Консистентный онлайн-бэкап работающей WAL SQLite через VACUUM INTO
./bin/pingme backup
```

## Итог

Модульный монолит. Самое сложное — календарная логика, високосные годы, месяцы, часовые пояса, DST и пропущенные события. Покрыть unit-тестами. Макеты в архиве — статические реконструкции интерактивных иллюстраций из чата, не готовый frontend. Дополнительные уточнения надёжности и годового расписания добавлены при упаковке; это предложения, не утверждённые пользователем требования.
