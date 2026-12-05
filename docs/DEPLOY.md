# Руководство по локальному запуску и Production Deploy

## 1. Локальный запуск (разработка)

### Требования
- Go 1.24+
- Node.js 20+ и npm (для сборки фронтенда в `web/dist` перед компиляцией Go-бинарника)

### Вариант А: Быстрый запуск локально без Telegram-токена (UI + API + SQLite)
Для проверки интерфейса Mini App в обычном браузере предусмотрен флаг `DEV_ALLOW_MOCK_AUTH=true` (в production всегда `false`):

```bash
make dev
# или напрямую:
DEV_ALLOW_MOCK_AUTH=true HTTP_ADDR=:8080 DATABASE_PATH=./data/pingme.db go run ./cmd/pingme serve
```

Откройте `http://localhost:8080` и нажмите **«Войти»** (с `dev` в поле входа).

### Вариант Б: Локальный запуск с реальным Telegram-ботом и Mini App
1. Создайте бота через `@BotFather` (`/newbot`) и получите `TELEGRAM_BOT_TOKEN`.
2. Для открытия Mini App внутри Telegram требуется HTTPS-туннель (например, `cloudflared tunnel --url http://localhost:8080` или `ngrok http 8080`).
3. Создайте `.env` из шаблона:
   ```bash
   cp .env.example .env
   ```
   Заполните `TELEGRAM_BOT_TOKEN` и `MINI_APP_URL=https://<ваш-туннель>` (оставьте `DEV_ALLOW_MOCK_AUTH=false`).
4. Запустите:
   ```bash
   set -a && source .env && set +a
   go run ./cmd/pingme serve
   ```
5. Откройте бота в Telegram и отправьте `/start`.

### Запуск тестов и сборка
```bash
# Проверка типов Svelte + сборка Vite + все Go unit/integration тесты с -race (без реального токена!)
make test

# Сборка единого автономного бинарника (bin/pingme)
make build
```

---

## 2. Production Deploy

Telegram Mini Apps требуют **HTTPS** с валидным сертификатом. В проекте подготовлены два штатных способа деплоя без лишней инфраструктуры.

### Подготовка Telegram-бота (`@BotFather`)
1. Отправьте `/newbot` (или выберите существующего бота) и скопируйте токен.
2. При необходимости настройте кнопку меню в `@BotFather` (`/setmenubutton` -> укажите `https://your-domain.com`) — сервис также автоматически регистрирует команды и `ChatMenuButton` при старте, если задан `MINI_APP_URL`.

### Способ 1: Docker Compose + Caddy

1. На сервере (VPS с открытыми портами `80` и `443` и A-записью домена на IP сервера):
   ```bash
   git clone <repo-url> <app-dir>
   cd <app-dir>
   cp .env.example .env
   ```
2. Отредактируйте `.env`:
   ```dotenv
   DOMAIN=reminders.example.com
   MINI_APP_URL=https://reminders.example.com
   TELEGRAM_BOT_TOKEN=123456789:ABCDEF...
   AUTH_SECRET=<результат команды: openssl rand -hex 32>
   DEV_ALLOW_MOCK_AUTH=false
   BACKUP_INTERVAL=24h
   ```
3. Создайте каталог данных с правами пользователя контейнера (`uid 10001`):
   ```bash
   mkdir -p data/backups
   chown -R 10001:10001 data
   ```
4. Запустите стек:
   ```bash
   docker compose up -d --build
   ```
5. Проверьте состояние:
   ```bash
   docker compose ps
   curl -fsS https://reminders.example.com/healthz
   ```
   Caddy автоматически выпустит и будет продлевать сертификат Let's Encrypt.

### Способ 2: `systemd` + Nginx или Caddy (без Docker)

1. Локально скопируйте `.deploy.env.example` в `.deploy.env` (файл добавлен в `.gitignore` и не попадает в Git) и укажите свои параметры сервера, домен и пути:
   ```bash
   cp .deploy.env.example .deploy.env
   ```
2. Сгенерируйте готовые конфиги (`deploy/local/pingme.service` и `deploy/local/pingme.nginx.conf` — также игнорируются Git):
   ```bash
   make render-deploy
   ```
3. На сервере создайте системного пользователя `pingme`, рабочую директорию и файл окружения (с правами `0600`), установите `pingme.service` в `/etc/systemd/system/` и настройте reverse proxy (Nginx из `deploy/local/pingme.nginx.conf` + Certbot либо Caddy) на `127.0.0.1:8080`.
4. Для сборки статического Linux-бинарника со встроенным фронтендом и деплоя по SSH в одну команду:
   ```bash
   make deploy
   ```

---

## 3. Резервное копирование SQLite (WAL-safe)

**Важно:** Не копируйте файл `pingme.db` простым `cp` во время работы сервиса в режиме `WAL` (часть транзакций находится в `pingme.db-wal`).

В PingMe встроен консистентный онлайн-бэкап через `VACUUM INTO`:

1. **Автоматический периодический бэкап:** задайте в `.env`:
   ```dotenv
   BACKUP_DIR=./data/backups
   BACKUP_INTERVAL=24h
   ```
2. **Ручной или cron-бэкап одной командой (без остановки сервиса):**
   ```bash
   # На сервере (systemd):
   <path-to-pingme> backup <path-to-backups>/manual.db

   # В Docker Compose:
   docker exec pingme /app/pingme backup
   ```
