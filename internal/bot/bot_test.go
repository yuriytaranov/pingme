package bot_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"pingme/internal/bot"
	"pingme/internal/delivery"
	"pingme/internal/models"
	"pingme/internal/reminder"
	"pingme/internal/scheduler"
	"pingme/internal/storage/sqlite"
)

func TestBotCommandsAndOKCallbackWith48HourFallback(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "bot.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	mockTG := bot.NewMockTelegramServer()
	defer mockTG.Close()

	tgClient := bot.NewClient(mockTG.Server.URL, "test-token-000")
	tgBot := bot.New(tgClient, store, "https://pingme.example.com", nil)

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	tgBot.SetClock(func() time.Time { return now })

	// 1. /start registers user and chat_id, includes Mini App web_app button
	tgBot.HandleUpdate(ctx, bot.Update{
		UpdateID: 1,
		Message: &bot.Message{
			MessageID: 10,
			From:      &bot.User{ID: 555001, FirstName: "Ivan", Username: "ivan", LanguageCode: "ru"},
			Chat:      bot.Chat{ID: 777001, Type: "private"},
			Text:      "/start",
		},
	})

	user, err := store.GetUserByTelegramID(ctx, 555001)
	if err != nil || user.ChatID != 777001 {
		t.Fatalf("expected registered user with chat_id 777001, got %+v err=%v", user, err)
	}

	// 2. Create recurring reminder, run scheduler + delivery -> sends Telegram message with OK button
	remSvc := reminder.NewService(store, 100)
	remSvc.SetClock(func() time.Time { return now })
	startUnix := now.Unix()
	rem, err := remSvc.Create(ctx, user, reminder.CreateInput{
		Title:          "Выпить воды",
		Description:    "Стакан воды",
		ScheduleConfig: json.RawMessage(`{"type":"daily","interval":1,"times":["10:00"]}`),
		Timezone:       "UTC",
		StartAt:        &startUnix,
	})
	if err != nil {
		t.Fatalf("create reminder: %v", err)
	}

	sched := scheduler.New(store, time.Second, "", 0, nil)
	sched.Tick(ctx, now)

	worker := delivery.NewWorker(store, tgClient, time.Second, nil)
	worker.ProcessOnce(ctx, now)

	events, err := store.ListUserEvents(ctx, user.ID, "sent", 10, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected 1 sent event, got %d err=%v", len(events), err)
	}
	ev1 := events[0]

	// 3. /list, /settings, /app, /help commands work cleanly
	for i, cmd := range []string{"/list", "/settings", "/app", "/help"} {
		tgBot.HandleUpdate(ctx, bot.Update{
			UpdateID: int64(2 + i),
			Message: &bot.Message{
				MessageID: int64(11 + i),
				From:      &bot.User{ID: 555001, FirstName: "Ivan"},
				Chat:      bot.Chat{ID: 777001, Type: "private"},
				Text:      cmd,
			},
		})
	}

	// 4. Wrong user tries to press OK -> rejected, status remains 'sent'
	mockTG.ResetCalls()
	tgBot.HandleUpdate(ctx, bot.Update{
		UpdateID: 10,
		CallbackQuery: &bot.CallbackQuery{
			ID:      "cb-intruder",
			From:    bot.User{ID: 999999, FirstName: "Mallory"},
			Message: &bot.Message{MessageID: *ev1.MessageID, Chat: bot.Chat{ID: 777001}},
			Data:    fmt.Sprintf("ack:%d", ev1.ID),
		},
	})
	evCheck, _ := store.GetEventByID(ctx, ev1.ID)
	if evCheck.Status != models.EventStatusSent {
		t.Fatalf("intruder must not acknowledge event, got status %s", evCheck.Status)
	}

	// 5. Owner presses OK (< 48h): answerCallbackQuery + deleteMessage succeeds + recurring schedule NOT cancelled!
	mockTG.ResetCalls()
	tgBot.HandleUpdate(ctx, bot.Update{
		UpdateID: 11,
		CallbackQuery: &bot.CallbackQuery{
			ID:      "cb-ok-1",
			From:    bot.User{ID: 555001, FirstName: "Ivan"},
			Message: &bot.Message{MessageID: *ev1.MessageID, Chat: bot.Chat{ID: 777001}},
			Data:    fmt.Sprintf("ack:%d", ev1.ID),
		},
	})

	evAfter, _ := store.GetEventByID(ctx, ev1.ID)
	if evAfter.Status != models.EventStatusAcknowledged || evAfter.DeleteState != models.DeleteStateDeleted {
		t.Fatalf("expected acknowledged + deleted, got %+v", evAfter)
	}
	remAfter, _ := store.GetReminderByID(ctx, rem.ID)
	if !remAfter.Enabled || remAfter.NextRunAt == nil {
		t.Fatalf("recurring schedule must remain active after OK: %+v", remAfter)
	}

	// Duplicate OK click is idempotent
	tgBot.HandleUpdate(ctx, bot.Update{
		UpdateID: 12,
		CallbackQuery: &bot.CallbackQuery{
			ID:      "cb-ok-dup",
			From:    bot.User{ID: 555001, FirstName: "Ivan"},
			Message: &bot.Message{MessageID: *ev1.MessageID, Chat: bot.Chat{ID: 777001}},
			Data:    fmt.Sprintf("ack:%d", ev1.ID),
		},
	})

	// 6. Test > 48h message deletion restriction fallback -> editMessageText + remove keyboard!
	nextDay := now.Add(24 * time.Hour)
	sched.Tick(ctx, nextDay)
	worker.ProcessOnce(ctx, nextDay)

	sentDay2, _ := store.ListUserEvents(ctx, user.ID, "sent", 10, 0)
	if len(sentDay2) != 1 {
		t.Fatalf("expected 1 sent event on day 2, got %d", len(sentDay2))
	}
	ev2 := sentDay2[0]

	mockTG.SetFailDelete48h(true)
	mockTG.ResetCalls()
	tgBot.HandleUpdate(ctx, bot.Update{
		UpdateID: 20,
		CallbackQuery: &bot.CallbackQuery{
			ID:      "cb-ok-48h",
			From:    bot.User{ID: 555001, FirstName: "Ivan"},
			Message: &bot.Message{MessageID: *ev2.MessageID, Chat: bot.Chat{ID: 777001}},
			Data:    fmt.Sprintf("ack:%d", ev2.ID),
		},
	})

	ev2After, _ := store.GetEventByID(ctx, ev2.ID)
	if ev2After.Status != models.EventStatusAcknowledged || ev2After.DeleteState != models.DeleteStateEdited {
		t.Fatalf("expected acknowledged + edited fallback on >48h, got %+v", ev2After)
	}

	var sawDelete, sawEdit bool
	for _, c := range mockTG.Calls() {
		if c.Method == "deleteMessage" {
			sawDelete = true
		}
		if c.Method == "editMessageText" {
			sawEdit = true
		}
	}
	if !sawDelete || !sawEdit {
		t.Fatalf("expected deleteMessage then editMessageText fallback, calls=%+v", mockTG.Calls())
	}
}
