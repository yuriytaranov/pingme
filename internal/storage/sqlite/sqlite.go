package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"pingme/internal/models"
	"pingme/migrations"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
)

type Store struct {
	db *sql.DB
}

type AckResult struct {
	Event        models.ReminderEvent
	AlreadyAcked bool
	Title        string
	Description  string
	Timezone     string
}

func Open(ctx context.Context, dbPath string) (*Store, error) {
	isMemory := dbPath == ":memory:" || strings.Contains(dbPath, "mode=memory")
	if !isMemory {
		dir := filepath.Dir(dbPath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db dir: %w", err)
			}
		}
	}

	dsn := buildDSN(dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	if isMemory {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(4)
		db.SetMaxIdleConns(4)
		db.SetConnMaxLifetime(0)
	}

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}

	return s, nil
}

func buildDSN(dbPath string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")

	sep := "?"
	if strings.Contains(dbPath, "?") {
		sep = "&"
	}
	return dbPath + sep + q.Encode()
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) DB() *sql.DB {
	return s.db
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) Migrate(ctx context.Context) error {
	const createMigrations = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at INTEGER NOT NULL
);`
	if _, err := s.db.ExecContext(ctx, createMigrations); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)

	now := time.Now().UTC().Unix()
	for _, name := range files {
		var exists int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM schema_migrations WHERE version = ?`, name).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check migration %s: %w", name, err)
		}

		content, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("exec migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, name, now); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}

	return nil
}

// Backup performs an atomic online backup of a live WAL SQLite database using VACUUM INTO.
func (s *Store) Backup(ctx context.Context, destPath string) error {
	if strings.TrimSpace(destPath) == "" {
		return fmt.Errorf("backup destination path is empty")
	}
	absPath, err := filepath.Abs(destPath)
	if err != nil {
		return fmt.Errorf("resolve backup path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	// VACUUM INTO requires target file not to exist yet.
	if _, err := os.Stat(absPath); err == nil {
		if err := os.Remove(absPath); err != nil {
			return fmt.Errorf("remove existing backup target: %w", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, absPath); err != nil {
		return fmt.Errorf("vacuum into %s: %w", absPath, err)
	}
	return nil
}

// UpsertUserFromTelegram registers or updates a Telegram user while preserving existing settings and non-zero chat_id.
func (s *Store) UpsertUserFromTelegram(
	ctx context.Context,
	telegramID int64,
	chatID int64,
	username string,
	firstName string,
	defaultLang string,
	defaultTZ string,
	now int64,
) (*models.User, error) {
	if defaultLang == "" {
		defaultLang = "ru"
	}
	if defaultTZ == "" {
		defaultTZ = "UTC"
	}

	const q = `
INSERT INTO users (
    telegram_id, chat_id, username, first_name, timezone, language,
    notifications_enabled, snooze_minutes, silent_notifications, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, 1, 0, 0, ?, ?)
ON CONFLICT(telegram_id) DO UPDATE SET
    chat_id = CASE WHEN excluded.chat_id != 0 THEN excluded.chat_id ELSE users.chat_id END,
    username = CASE WHEN excluded.username != '' THEN excluded.username ELSE users.username END,
    first_name = CASE WHEN excluded.first_name != '' THEN excluded.first_name ELSE users.first_name END,
    updated_at = excluded.updated_at
`
	if _, err := s.db.ExecContext(ctx, q, telegramID, chatID, username, firstName, defaultTZ, defaultLang, now, now); err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	return s.GetUserByTelegramID(ctx, telegramID)
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	const q = `
SELECT id, telegram_id, chat_id, username, first_name, timezone, language,
       notifications_enabled, snooze_minutes, silent_notifications, created_at, updated_at
FROM users WHERE id = ?`
	return scanUser(s.db.QueryRowContext(ctx, q, id))
}

func (s *Store) GetUserByTelegramID(ctx context.Context, telegramID int64) (*models.User, error) {
	const q = `
SELECT id, telegram_id, chat_id, username, first_name, timezone, language,
       notifications_enabled, snooze_minutes, silent_notifications, created_at, updated_at
FROM users WHERE telegram_id = ?`
	return scanUser(s.db.QueryRowContext(ctx, q, telegramID))
}

func (s *Store) UpdateUserSettings(ctx context.Context, userID int64, upd models.UserSettingsUpdate, now int64) (*models.User, error) {
	u, err := s.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if upd.Timezone != nil {
		u.Timezone = *upd.Timezone
	}
	if upd.Language != nil {
		u.Language = *upd.Language
	}
	if upd.NotificationsEnabled != nil {
		u.NotificationsEnabled = *upd.NotificationsEnabled
	}
	if upd.SnoozeMinutes != nil {
		u.SnoozeMinutes = *upd.SnoozeMinutes
	}
	if upd.SilentNotifications != nil {
		u.SilentNotifications = *upd.SilentNotifications
	}

	const q = `
UPDATE users
SET timezone = ?, language = ?, notifications_enabled = ?, snooze_minutes = ?, silent_notifications = ?, updated_at = ?
WHERE id = ?`
	if _, err := s.db.ExecContext(ctx, q,
		u.Timezone,
		u.Language,
		boolToInt(u.NotificationsEnabled),
		u.SnoozeMinutes,
		boolToInt(u.SilentNotifications),
		now,
		userID,
	); err != nil {
		return nil, fmt.Errorf("update user settings: %w", err)
	}
	return s.GetUserByID(ctx, userID)
}

func scanUser(row *sql.Row) (*models.User, error) {
	var u models.User
	var notif, silent int
	err := row.Scan(
		&u.ID, &u.TelegramID, &u.ChatID, &u.Username, &u.FirstName,
		&u.Timezone, &u.Language, &notif, &u.SnoozeMinutes, &silent,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.NotificationsEnabled = notif != 0
	u.SilentNotifications = silent != 0
	return &u, nil
}

func (s *Store) CountRemindersByUser(ctx context.Context, userID int64) (int, error) {
	var cnt int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reminders WHERE user_id = ? AND deleted_at IS NULL`, userID).Scan(&cnt)
	return cnt, err
}

func (s *Store) CreateReminder(ctx context.Context, r *models.Reminder) (*models.Reminder, error) {
	const q = `
INSERT INTO reminders (
    user_id, title, description, schedule_type, schedule_config, timezone,
    start_at, end_at, max_runs, run_count, next_run_at, enabled, deleted_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)`

	res, err := s.db.ExecContext(ctx, q,
		r.UserID,
		r.Title,
		r.Description,
		r.ScheduleType,
		string(r.ScheduleConfig),
		r.Timezone,
		r.StartAt,
		nullInt64(r.EndAt),
		nullInt(r.MaxRuns),
		r.RunCount,
		nullInt64(r.NextRunAt),
		boolToInt(r.Enabled),
		r.CreatedAt,
		r.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert reminder: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("last insert id: %w", err)
	}
	return s.GetReminderByID(ctx, id)
}

func (s *Store) GetReminderByID(ctx context.Context, id int64) (*models.Reminder, error) {
	const q = `
SELECT id, user_id, title, description, schedule_type, schedule_config, timezone,
       start_at, end_at, max_runs, run_count, next_run_at, enabled, deleted_at, created_at, updated_at
FROM reminders
WHERE id = ? AND deleted_at IS NULL`
	return scanReminder(s.db.QueryRowContext(ctx, q, id))
}

func (s *Store) GetReminderForUser(ctx context.Context, id, userID int64) (*models.Reminder, error) {
	r, err := s.GetReminderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.UserID != userID {
		return nil, ErrForbidden
	}
	return r, nil
}

func (s *Store) ListRemindersByUser(ctx context.Context, userID int64, filter string) ([]models.Reminder, error) {
	base := `
SELECT id, user_id, title, description, schedule_type, schedule_config, timezone,
       start_at, end_at, max_runs, run_count, next_run_at, enabled, deleted_at, created_at, updated_at
FROM reminders
WHERE user_id = ? AND deleted_at IS NULL`

	switch filter {
	case "active":
		base += ` AND enabled = 1`
	case "archived":
		base += ` AND enabled = 0`
	}
	base += ` ORDER BY enabled DESC, CASE WHEN next_run_at IS NULL THEN 1 ELSE 0 END ASC, next_run_at ASC, id DESC`

	rows, err := s.db.QueryContext(ctx, base, userID)
	if err != nil {
		return nil, fmt.Errorf("list reminders: %w", err)
	}
	defer rows.Close()

	out := make([]models.Reminder, 0)
	for rows.Next() {
		r, err := scanReminderRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *Store) UpdateReminder(ctx context.Context, r *models.Reminder) (*models.Reminder, error) {
	const q = `
UPDATE reminders
SET title = ?, description = ?, schedule_type = ?, schedule_config = ?, timezone = ?,
    start_at = ?, end_at = ?, max_runs = ?, next_run_at = ?, enabled = ?, updated_at = ?
WHERE id = ? AND user_id = ? AND deleted_at IS NULL`

	res, err := s.db.ExecContext(ctx, q,
		r.Title,
		r.Description,
		r.ScheduleType,
		string(r.ScheduleConfig),
		r.Timezone,
		r.StartAt,
		nullInt64(r.EndAt),
		nullInt(r.MaxRuns),
		nullInt64(r.NextRunAt),
		boolToInt(r.Enabled),
		r.UpdatedAt,
		r.ID,
		r.UserID,
	)
	if err != nil {
		return nil, fmt.Errorf("update reminder: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetReminderByID(ctx, r.ID)
}

func (s *Store) SetReminderEnabled(ctx context.Context, id, userID int64, enabled bool, nextRunAt *int64, now int64) (*models.Reminder, error) {
	if _, err := s.GetReminderForUser(ctx, id, userID); err != nil {
		return nil, err
	}
	const q = `
UPDATE reminders
SET enabled = ?, next_run_at = ?, updated_at = ?
WHERE id = ? AND user_id = ? AND deleted_at IS NULL`
	if _, err := s.db.ExecContext(ctx, q, boolToInt(enabled), nullInt64(nextRunAt), now, id, userID); err != nil {
		return nil, fmt.Errorf("set reminder enabled: %w", err)
	}
	return s.GetReminderByID(ctx, id)
}

// SoftDeleteReminder marks the reminder deleted so past event history remains intact, while dropping unsent queue items.
func (s *Store) SoftDeleteReminder(ctx context.Context, id, userID int64, now int64) error {
	if _, err := s.GetReminderForUser(ctx, id, userID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE reminders
SET deleted_at = ?, enabled = 0, next_run_at = NULL, updated_at = ?
WHERE id = ? AND user_id = ? AND deleted_at IS NULL`, now, now, id, userID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("soft delete reminder: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM reminder_events
WHERE reminder_id = ? AND status IN ('pending', 'retry')`, id); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("purge unsent events: %w", err)
	}
	return tx.Commit()
}

func (s *Store) ListDueReminders(ctx context.Context, now int64, limit int) ([]models.Reminder, error) {
	const q = `
SELECT id, user_id, title, description, schedule_type, schedule_config, timezone,
       start_at, end_at, max_runs, run_count, next_run_at, enabled, deleted_at, created_at, updated_at
FROM reminders
WHERE enabled = 1 AND deleted_at IS NULL AND next_run_at IS NOT NULL AND next_run_at <= ?
ORDER BY next_run_at ASC
LIMIT ?`

	rows, err := s.db.QueryContext(ctx, q, now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due reminders: %w", err)
	}
	defer rows.Close()

	var out []models.Reminder
	for rows.Next() {
		r, err := scanReminderRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ScheduleReminderBatch atomically inserts missed/pending events and advances next_run_at if the reminder wasn't concurrently modified.
func (s *Store) ScheduleReminderBatch(
	ctx context.Context,
	reminderID int64,
	expectedUpdatedAt int64,
	missedTimes []int64,
	pendingTime *int64,
	nextRunAt *int64,
	enabled bool,
	runIncrement int,
	now int64,
) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}

	res, err := tx.ExecContext(ctx, `
UPDATE reminders
SET next_run_at = ?, enabled = ?, run_count = run_count + ?
WHERE id = ? AND updated_at = ? AND enabled = 1 AND deleted_at IS NULL`,
		nullInt64(nextRunAt),
		boolToInt(enabled),
		runIncrement,
		reminderID,
		expectedUpdatedAt,
	)
	if err != nil {
		_ = tx.Rollback()
		return false, fmt.Errorf("advance reminder: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		_ = tx.Rollback()
		return false, nil
	}

	const insertEvt = `
INSERT OR IGNORE INTO reminder_events (
    reminder_id, chat_id, scheduled_at, status, attempts, next_attempt_at, is_snooze, created_at
) VALUES (?, 0, ?, ?, 0, ?, 0, ?)`

	for _, mt := range missedTimes {
		if _, err := tx.ExecContext(ctx, insertEvt, reminderID, mt, string(models.EventStatusMissed), 0, now); err != nil {
			_ = tx.Rollback()
			return false, fmt.Errorf("insert missed event: %w", err)
		}
	}

	if pendingTime != nil {
		if _, err := tx.ExecContext(ctx, insertEvt, reminderID, *pendingTime, string(models.EventStatusPending), now, now); err != nil {
			_ = tx.Rollback()
			return false, fmt.Errorf("insert pending event: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) CreateImmediateEvent(ctx context.Context, reminderID int64, chatID int64, scheduledAt int64, isSnooze bool, now int64) (*models.ReminderEvent, error) {
	// Ensure uniqueness on (reminder_id, scheduled_at) by bumping scheduled_at by 1s if already taken.
	for offset := int64(0); offset < 60; offset++ {
		ts := scheduledAt + offset
		res, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO reminder_events (
    reminder_id, chat_id, scheduled_at, status, attempts, next_attempt_at, is_snooze, created_at
) VALUES (?, ?, ?, ?, 0, ?, ?, ?)`,
			reminderID, chatID, ts, string(models.EventStatusPending), now, boolToInt(isSnooze), now,
		)
		if err != nil {
			return nil, fmt.Errorf("insert immediate event: %w", err)
		}
		affected, _ := res.RowsAffected()
		if affected > 0 {
			id, err := res.LastInsertId()
			if err != nil {
				return nil, err
			}
			return s.GetEventByID(ctx, id)
		}
	}
	return nil, fmt.Errorf("could not allocate unique scheduled_at for reminder %d", reminderID)
}

func (s *Store) GetEventByID(ctx context.Context, id int64) (*models.ReminderEvent, error) {
	const q = `
SELECT e.id, e.reminder_id, r.title, r.description, e.chat_id, e.scheduled_at, e.sent_at, e.acknowledged_at,
       e.message_id, e.delete_state, e.status, e.attempts, e.next_attempt_at, e.is_snooze, e.last_error, e.created_at
FROM reminder_events e
JOIN reminders r ON r.id = e.reminder_id
WHERE e.id = ?`
	return scanEvent(s.db.QueryRowContext(ctx, q, id))
}

func (s *Store) ListDueDeliveryTasks(ctx context.Context, now int64, limit int) ([]models.DeliveryTask, error) {
	const q = `
SELECT e.id, e.reminder_id, r.title, r.description, e.chat_id, e.scheduled_at, e.sent_at, e.acknowledged_at,
       e.message_id, e.delete_state, e.status, e.attempts, e.next_attempt_at, e.is_snooze, e.last_error, e.created_at,
       u.id, u.telegram_id, u.chat_id, u.notifications_enabled, u.snooze_minutes, u.silent_notifications, r.timezone
FROM reminder_events e
JOIN reminders r ON r.id = e.reminder_id
JOIN users u ON u.id = r.user_id
WHERE e.status IN ('pending', 'retry') AND e.next_attempt_at <= ?
ORDER BY e.next_attempt_at ASC, e.id ASC
LIMIT ?`

	rows, err := s.db.QueryContext(ctx, q, now, limit)
	if err != nil {
		return nil, fmt.Errorf("list due delivery tasks: %w", err)
	}
	defer rows.Close()

	var tasks []models.DeliveryTask
	for rows.Next() {
		var t models.DeliveryTask
		var sentAt, ackAt, msgID sql.NullInt64
		var lastErr sql.NullString
		var status, delState string
		var isSnooze, notifEnabled, silent int

		if err := rows.Scan(
			&t.Event.ID,
			&t.Event.ReminderID,
			&t.Title,
			&t.Description,
			&t.Event.ChatID,
			&t.Event.ScheduledAt,
			&sentAt,
			&ackAt,
			&msgID,
			&delState,
			&status,
			&t.Event.Attempts,
			&t.Event.NextAttemptAt,
			&isSnooze,
			&lastErr,
			&t.Event.CreatedAt,
			&t.UserID,
			&t.TelegramID,
			&t.UserChatID,
			&notifEnabled,
			&t.SnoozeMinutes,
			&silent,
			&t.Timezone,
		); err != nil {
			return nil, err
		}
		t.Event.ReminderTitle = t.Title
		t.Event.ReminderDesc = t.Description
		t.Event.SentAt = ptrInt64(sentAt)
		t.Event.AcknowledgedAt = ptrInt64(ackAt)
		t.Event.MessageID = ptrInt64(msgID)
		t.Event.DeleteState = models.DeleteState(delState)
		t.Event.Status = models.EventStatus(status)
		t.Event.IsSnooze = isSnooze != 0
		t.Event.LastError = ptrString(lastErr)
		t.NotificationsEnabled = notifEnabled != 0
		t.SilentNotifications = silent != 0
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) MarkEventSent(ctx context.Context, eventID int64, chatID int64, messageID int64, sentAt int64) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE reminder_events
SET status = ?, chat_id = ?, message_id = ?, sent_at = ?, attempts = attempts + 1, last_error = NULL
WHERE id = ? AND status != ?`,
		string(models.EventStatusSent), chatID, messageID, sentAt, eventID, string(models.EventStatusAcknowledged),
	)
	return err
}

func (s *Store) MarkEventRetry(ctx context.Context, eventID int64, attempts int, nextAttemptAt int64, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE reminder_events
SET status = ?, attempts = ?, next_attempt_at = ?, last_error = ?
WHERE id = ? AND status IN ('pending', 'retry')`,
		string(models.EventStatusRetry), attempts, nextAttemptAt, lastErr, eventID,
	)
	return err
}

func (s *Store) MarkEventFailed(ctx context.Context, eventID int64, attempts int, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE reminder_events
SET status = ?, attempts = ?, last_error = ?
WHERE id = ? AND status IN ('pending', 'retry')`,
		string(models.EventStatusFailed), attempts, lastErr, eventID,
	)
	return err
}

func (s *Store) AcknowledgeEvent(ctx context.Context, eventID int64, telegramUserID int64, now int64) (*AckResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}

	var res AckResult
	var ownerTgID, userChatID int64
	var sentAt, ackAt, msgID sql.NullInt64
	var lastErr sql.NullString
	var status, delState string
	var isSnooze int

	err = tx.QueryRowContext(ctx, `
SELECT e.id, e.reminder_id, r.title, r.description, r.timezone, e.chat_id, e.scheduled_at, e.sent_at, e.acknowledged_at,
       e.message_id, e.delete_state, e.status, e.attempts, e.next_attempt_at, e.is_snooze, e.last_error, e.created_at,
       u.telegram_id, u.chat_id
FROM reminder_events e
JOIN reminders r ON r.id = e.reminder_id
JOIN users u ON u.id = r.user_id
WHERE e.id = ?`, eventID).Scan(
		&res.Event.ID,
		&res.Event.ReminderID,
		&res.Title,
		&res.Description,
		&res.Timezone,
		&res.Event.ChatID,
		&res.Event.ScheduledAt,
		&sentAt,
		&ackAt,
		&msgID,
		&delState,
		&status,
		&res.Event.Attempts,
		&res.Event.NextAttemptAt,
		&isSnooze,
		&lastErr,
		&res.Event.CreatedAt,
		&ownerTgID,
		&userChatID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, ErrNotFound
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if ownerTgID != telegramUserID {
		_ = tx.Rollback()
		return nil, ErrForbidden
	}

	res.Event.ReminderTitle = res.Title
	res.Event.ReminderDesc = res.Description
	res.Event.SentAt = ptrInt64(sentAt)
	res.Event.AcknowledgedAt = ptrInt64(ackAt)
	res.Event.MessageID = ptrInt64(msgID)
	res.Event.DeleteState = models.DeleteState(delState)
	res.Event.Status = models.EventStatus(status)
	res.Event.IsSnooze = isSnooze != 0
	res.Event.LastError = ptrString(lastErr)
	if res.Event.ChatID == 0 {
		res.Event.ChatID = userChatID
	}

	if res.Event.Status == models.EventStatusAcknowledged {
		res.AlreadyAcked = true
		_ = tx.Rollback()
		return &res, nil
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE reminder_events
SET status = ?, acknowledged_at = COALESCE(acknowledged_at, ?)
WHERE id = ?`, string(models.EventStatusAcknowledged), now, eventID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	res.Event.Status = models.EventStatusAcknowledged
	res.Event.AcknowledgedAt = &now
	return &res, nil
}

func (s *Store) UpdateEventDeleteState(ctx context.Context, eventID int64, state models.DeleteState) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reminder_events SET delete_state = ? WHERE id = ?`, string(state), eventID)
	return err
}

func (s *Store) ListUserEvents(ctx context.Context, userID int64, statusFilter string, limit, offset int) ([]models.ReminderEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	base := `
SELECT e.id, e.reminder_id, r.title, r.description, e.chat_id, e.scheduled_at, e.sent_at, e.acknowledged_at,
       e.message_id, e.delete_state, e.status, e.attempts, e.next_attempt_at, e.is_snooze, e.last_error, e.created_at
FROM reminder_events e
JOIN reminders r ON r.id = e.reminder_id
WHERE r.user_id = ?`

	args := []any{userID}
	switch statusFilter {
	case "acknowledged", "done":
		base += ` AND e.status = 'acknowledged'`
	case "missed":
		base += ` AND e.status IN ('missed', 'failed')`
	case "sent":
		base += ` AND e.status = 'sent'`
	case "pending":
		base += ` AND e.status IN ('pending', 'retry')`
	}

	base += ` ORDER BY e.scheduled_at DESC, e.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, base, args...)
	if err != nil {
		return nil, fmt.Errorf("list user events: %w", err)
	}
	defer rows.Close()

	out := make([]models.ReminderEvent, 0)
	for rows.Next() {
		ev, err := scanEventRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanReminder(row *sql.Row) (*models.Reminder, error) {
	r, err := scanReminderFrom(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

func scanReminderRows(rows *sql.Rows) (*models.Reminder, error) {
	return scanReminderFrom(rows)
}

func scanReminderFrom(sc rowScanner) (*models.Reminder, error) {
	var r models.Reminder
	var cfgStr string
	var endAt, nextRunAt, deletedAt sql.NullInt64
	var maxRuns sql.NullInt64
	var enabled int

	if err := sc.Scan(
		&r.ID, &r.UserID, &r.Title, &r.Description, &r.ScheduleType, &cfgStr, &r.Timezone,
		&r.StartAt, &endAt, &maxRuns, &r.RunCount, &nextRunAt, &enabled, &deletedAt, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return nil, err
	}

	r.ScheduleConfig = json.RawMessage(cfgStr)
	r.EndAt = ptrInt64(endAt)
	if maxRuns.Valid {
		v := int(maxRuns.Int64)
		r.MaxRuns = &v
	}
	r.NextRunAt = ptrInt64(nextRunAt)
	r.Enabled = enabled != 0
	r.DeletedAt = ptrInt64(deletedAt)
	return &r, nil
}

func scanEvent(row *sql.Row) (*models.ReminderEvent, error) {
	ev, err := scanEventFrom(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return ev, err
}

func scanEventRows(rows *sql.Rows) (*models.ReminderEvent, error) {
	return scanEventFrom(rows)
}

func scanEventFrom(sc rowScanner) (*models.ReminderEvent, error) {
	var e models.ReminderEvent
	var sentAt, ackAt, msgID sql.NullInt64
	var lastErr sql.NullString
	var delState, status string
	var isSnooze int

	if err := sc.Scan(
		&e.ID, &e.ReminderID, &e.ReminderTitle, &e.ReminderDesc, &e.ChatID, &e.ScheduledAt,
		&sentAt, &ackAt, &msgID, &delState, &status, &e.Attempts, &e.NextAttemptAt, &isSnooze, &lastErr, &e.CreatedAt,
	); err != nil {
		return nil, err
	}
	e.SentAt = ptrInt64(sentAt)
	e.AcknowledgedAt = ptrInt64(ackAt)
	e.MessageID = ptrInt64(msgID)
	e.DeleteState = models.DeleteState(delState)
	e.Status = models.EventStatus(status)
	e.IsSnooze = isSnooze != 0
	e.LastError = ptrString(lastErr)
	return &e, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func ptrInt64(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func ptrString(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	v := s.String
	return &v
}
