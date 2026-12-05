package sqlite_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"pingme/internal/models"
	"pingme/internal/storage/sqlite"
)

func TestOpenPragmasCRUDAndBackup(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "pingme.db")

	store, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	// Verify PRAGMAs apply across multiple pooled connections.
	conn1, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("conn1: %v", err)
	}
	defer conn1.Close()

	conn2, err := store.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("conn2: %v", err)
	}
	defer conn2.Close()

	for i, c := range []*struct {
		idx int
		q   func(string, ...any) error
	}{
		{1, func(q string, dest ...any) error { return conn1.QueryRowContext(ctx, q).Scan(dest...) }},
		{2, func(q string, dest ...any) error { return conn2.QueryRowContext(ctx, q).Scan(dest...) }},
	} {
		var fk int
		if err := c.q("PRAGMA foreign_keys;", &fk); err != nil || fk != 1 {
			t.Fatalf("conn %d foreign_keys = %d, err = %v", i+1, fk, err)
		}
		var journal string
		if err := c.q("PRAGMA journal_mode;", &journal); err != nil || journal != "wal" {
			t.Fatalf("conn %d journal_mode = %q, err = %v", i+1, journal, err)
		}
		var busy int
		if err := c.q("PRAGMA busy_timeout;", &busy); err != nil || busy != 5000 {
			t.Fatalf("conn %d busy_timeout = %d, err = %v", i+1, busy, err)
		}
	}

	// Upsert user from Mini App (chat_id=0), then from Bot (chat_id=777).
	u, err := store.UpsertUserFromTelegram(ctx, 100500, 0, "alice", "Alice", "ru", "Europe/Moscow", 1700000000)
	if err != nil {
		t.Fatalf("upsert user: %v", err)
	}
	if u.ChatID != 0 || u.Timezone != "Europe/Moscow" {
		t.Fatalf("unexpected user: %+v", u)
	}

	u, err = store.UpsertUserFromTelegram(ctx, 100500, 777888, "alice", "Alice", "en", "UTC", 1700000010)
	if err != nil {
		t.Fatalf("upsert user bot: %v", err)
	}
	if u.ChatID != 777888 || u.Timezone != "Europe/Moscow" {
		t.Fatalf("expected chat_id updated and timezone preserved: %+v", u)
	}

	// Create reminder
	nextRun := int64(1700003600)
	rem, err := store.CreateReminder(ctx, &models.Reminder{
		UserID:         u.ID,
		Title:          "Выпить воды",
		Description:    "Стакан воды",
		ScheduleType:   "daily",
		ScheduleConfig: json.RawMessage(`{"type":"daily","interval":1,"times":["09:00"]}`),
		Timezone:       "Europe/Moscow",
		StartAt:        1700000000,
		NextRunAt:      &nextRun,
		Enabled:        true,
		CreatedAt:      1700000010,
		UpdatedAt:      1700000010,
	})
	if err != nil {
		t.Fatalf("create reminder: %v", err)
	}

	// Schedule batch + acknowledge + soft delete preserving history
	nextRun2 := int64(1700090000)
	ok, err := store.ScheduleReminderBatch(ctx, rem.ID, rem.UpdatedAt, []int64{1700000000}, &nextRun, &nextRun2, true, 1, 1700003605)
	if err != nil || !ok {
		t.Fatalf("schedule batch: ok=%v err=%v", ok, err)
	}

	tasks, err := store.ListDueDeliveryTasks(ctx, 1700003605, 10)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 due delivery task, got %d (err=%v)", len(tasks), err)
	}
	evID := tasks[0].Event.ID

	if err := store.MarkEventSent(ctx, evID, u.ChatID, 42, 1700003606); err != nil {
		t.Fatalf("mark sent: %v", err)
	}

	// Unauthorized user cannot ack
	if _, err := store.AcknowledgeEvent(ctx, evID, 999999, 1700003610); err != sqlite.ErrForbidden {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}

	// Authorized user acks idempotently
	ack1, err := store.AcknowledgeEvent(ctx, evID, u.TelegramID, 1700003610)
	if err != nil || ack1.AlreadyAcked {
		t.Fatalf("ack1 failed: %+v err=%v", ack1, err)
	}
	ack2, err := store.AcknowledgeEvent(ctx, evID, u.TelegramID, 1700003620)
	if err != nil || !ack2.AlreadyAcked {
		t.Fatalf("ack2 expected idempotent AlreadyAcked, got %+v err=%v", ack2, err)
	}

	// Soft delete keeps acknowledged & missed history
	if err := store.SoftDeleteReminder(ctx, rem.ID, u.ID, 1700003700); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	events, err := store.ListUserEvents(ctx, u.ID, "all", 20, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("expected 2 preserved history events after soft delete, got %d (err=%v)", len(events), err)
	}

	// Online backup via VACUUM INTO
	backupPath := filepath.Join(tmpDir, "backups", "backup.db")
	if err := store.Backup(ctx, backupPath); err != nil {
		t.Fatalf("backup: %v", err)
	}
	bStore, err := sqlite.Open(ctx, backupPath)
	if err != nil {
		t.Fatalf("open backup db: %v", err)
	}
	defer bStore.Close()

	bEvents, err := bStore.ListUserEvents(ctx, u.ID, "all", 20, 0)
	if err != nil || len(bEvents) != 2 {
		t.Fatalf("backup db expected 2 events, got %d (err=%v)", len(bEvents), err)
	}
}
