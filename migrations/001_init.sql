CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    telegram_id INTEGER NOT NULL UNIQUE,
    chat_id INTEGER NOT NULL DEFAULT 0,
    username TEXT NOT NULL DEFAULT '',
    first_name TEXT NOT NULL DEFAULT '',
    timezone TEXT NOT NULL DEFAULT 'UTC',
    language TEXT NOT NULL DEFAULT 'ru',
    notifications_enabled INTEGER NOT NULL DEFAULT 1,
    snooze_minutes INTEGER NOT NULL DEFAULT 0,
    silent_notifications INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS reminders (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    schedule_type TEXT NOT NULL,
    schedule_config TEXT NOT NULL,
    timezone TEXT NOT NULL,
    start_at INTEGER NOT NULL,
    end_at INTEGER NULL,
    max_runs INTEGER NULL,
    run_count INTEGER NOT NULL DEFAULT 0,
    next_run_at INTEGER NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    deleted_at INTEGER NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS reminder_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    reminder_id INTEGER NOT NULL REFERENCES reminders(id) ON DELETE CASCADE,
    chat_id INTEGER NOT NULL DEFAULT 0,
    scheduled_at INTEGER NOT NULL,
    sent_at INTEGER NULL,
    acknowledged_at INTEGER NULL,
    message_id INTEGER NULL,
    delete_state TEXT NOT NULL DEFAULT 'none',
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL DEFAULT 0,
    is_snooze INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_reminders_scheduler
    ON reminders(next_run_at)
    WHERE enabled = 1 AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_reminders_user
    ON reminders(user_id, deleted_at, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_event_unique
    ON reminder_events(reminder_id, scheduled_at);

CREATE INDEX IF NOT EXISTS idx_events_delivery
    ON reminder_events(next_attempt_at)
    WHERE status IN ('pending', 'retry');

CREATE INDEX IF NOT EXISTS idx_events_reminder
    ON reminder_events(reminder_id, scheduled_at DESC);
