package scheduler_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"pingme/internal/delivery"
	"pingme/internal/models"
	"pingme/internal/reminder"
	"pingme/internal/scheduler"
	"pingme/internal/storage/sqlite"
)

type fakeSender struct {
	calls []int64
	fn    func(chatID int64, eventID int64) (int64, error)
}

func (f *fakeSender) SendReminderMessage(ctx context.Context, chatID int64, htmlText string, silent bool, eventID int64, snoozeMinutes int) (int64, error) {
	f.calls = append(f.calls, eventID)
	return f.fn(chatID, eventID)
}

func TestDowntimeMissedPolicyOnceAndDeliveryRetries(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	baseNow := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	user, err := store.UpsertUserFromTelegram(ctx, 111, 222, "bob", "Bob", "ru", "UTC", baseNow.Unix())
	if err != nil {
		t.Fatalf("upsert user: %v", err)
	}

	remSvc := reminder.NewService(store, 100)
	remSvc.SetClock(func() time.Time { return baseNow })

	// 1) Hourly reminder created at 09:00 UTC, then service has 4.5-hour downtime until 13:30 UTC!
	// Slots due: 09:00, 10:00, 11:00, 12:00, 13:00 -> 4 missed + ONLY 1 pending (13:00), next_run_at = 14:00!
	startAt := baseNow.Unix()
	hourly, err := remSvc.Create(ctx, user, reminder.CreateInput{
		Title:          "Hourly check",
		ScheduleConfig: json.RawMessage(`{"type":"interval","every":1,"unit":"hours"}`),
		Timezone:       "UTC",
		StartAt:        &startAt,
	})
	if err != nil {
		t.Fatalf("create hourly: %v", err)
	}

	// 2) Single-shot ("once") reminder at 12:00 UTC
	onceRem, err := remSvc.Create(ctx, user, reminder.CreateInput{
		Title:          "Once check",
		ScheduleConfig: json.RawMessage(`{"type":"once","datetime":"2026-12-05T12:00:00Z"}`),
		Timezone:       "UTC",
	})
	if err != nil {
		t.Fatalf("create once: %v", err)
	}

	sched := scheduler.New(store, 5*time.Second, "", 0, nil)
	wakeTime := time.Date(2026, 12, 5, 13, 30, 0, 0, time.UTC)
	if n := sched.Tick(ctx, wakeTime); n != 2 {
		t.Fatalf("expected 2 reminders processed, got %d", n)
	}

	updatedOnce, err := store.GetReminderByID(ctx, onceRem.ID)
	if err != nil {
		t.Fatalf("get once: %v", err)
	}
	if updatedOnce.Enabled || updatedOnce.NextRunAt != nil {
		t.Fatalf("once reminder should be disabled with nil next_run_at after firing: %+v", updatedOnce)
	}

	updatedHourly, err := store.GetReminderByID(ctx, hourly.ID)
	if err != nil {
		t.Fatalf("get hourly: %v", err)
	}
	wantNext := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC).Unix()
	if updatedHourly.NextRunAt == nil || *updatedHourly.NextRunAt != wantNext {
		t.Fatalf("hourly next_run_at = %v, want %d", updatedHourly.NextRunAt, wantNext)
	}

	// Verify queue has ONLY 2 pending events (13:00 for hourly + 12:00 for once) and 4 missed events!
	allEvents, err := store.ListUserEvents(ctx, user.ID, "all", 50, 0)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var pendingCnt, missedCnt int
	for _, ev := range allEvents {
		switch ev.Status {
		case models.EventStatusPending:
			pendingCnt++
		case models.EventStatusMissed:
			missedCnt++
		}
	}
	if pendingCnt != 2 || missedCnt != 4 {
		t.Fatalf("expected 2 pending and 4 missed events, got pending=%d missed=%d", pendingCnt, missedCnt)
	}

	// 3) Test delivery worker: 429 retry_after on first call, permanent 403 on second reminder, then success after retry_after!
	attemptByEvent := make(map[int64]int)
	sender := &fakeSender{
		fn: func(chatID int64, eventID int64) (int64, error) {
			attemptByEvent[eventID]++
			ev, _ := store.GetEventByID(ctx, eventID)
			if ev.ReminderID == onceRem.ID {
				return 0, &delivery.SendError{
					Temporary: false,
					Err:       errors.New("403 Forbidden: bot was blocked by the user"),
				}
			}
			if attemptByEvent[eventID] == 1 {
				return 0, &delivery.SendError{
					Temporary:  true,
					RetryAfter: 30 * time.Second,
					Err:        errors.New("429 Too Many Requests"),
				}
			}
			return 9001, nil
		},
	}

	worker := delivery.NewWorker(store, sender, time.Second, nil)
	worker.ProcessOnce(ctx, wakeTime)

	// Immediately 5s later (before 30s retry_after), nothing should be retried yet!
	if n := worker.ProcessOnce(ctx, wakeTime.Add(5*time.Second)); n != 0 {
		t.Fatalf("expected 0 tasks before retry_after expires, got %d", n)
	}

	// After 32s, the 429 event retries and succeeds!
	if n := worker.ProcessOnce(ctx, wakeTime.Add(32*time.Second)); n != 1 {
		t.Fatalf("expected 1 retried task after retry_after, got %d", n)
	}

	afterEvents, err := store.ListUserEvents(ctx, user.ID, "all", 50, 0)
	if err != nil {
		t.Fatalf("list after events: %v", err)
	}
	var sentCnt, failedCnt int
	for _, ev := range afterEvents {
		switch ev.Status {
		case models.EventStatusSent:
			sentCnt++
		case models.EventStatusFailed:
			failedCnt++
		}
	}
	if sentCnt != 1 || failedCnt != 1 {
		t.Fatalf("expected 1 sent and 1 failed, got sent=%d failed=%d", sentCnt, failedCnt)
	}
}
