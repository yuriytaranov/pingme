package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pingme/internal/app"
	"pingme/internal/auth"
	"pingme/internal/bot"
	"pingme/internal/config"
)

func TestFullEndToEndMonolithFlow(t *testing.T) {
	mockTG := bot.NewMockTelegramServer()
	defer mockTG.Close()

	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "pingme.db")
	botToken := "777888:MOCK_TOKEN_FOR_INTEGRATION_TEST"

	cfg := config.Config{
		HTTPAddr:           "127.0.0.1:0",
		DatabasePath:       dbPath,
		TelegramBotToken:   botToken,
		TelegramAPIBaseURL: mockTG.Server.URL,
		MiniAppURL:         "https://pingme.example.com",
		AuthSecret:         "integration-secret",
		AuthMaxAge:         time.Hour,
		SchedulerInterval:  50 * time.Millisecond,
		DeliveryInterval:   50 * time.Millisecond,
		MaxRemindersPerUsr: 50,
		RateLimitPerMinute: 200,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application, err := app.New(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	application.Bot.SetPollTimeout(0)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	baseURL := "http://" + ln.Addr().String()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- application.RunWithListener(ctx, ln)
	}()

	// 1. Verify embedded Mini App HTML is served on /
	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	htmlBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBody), "PingMe") {
		t.Fatalf("expected embedded Mini App HTML, got status %d", resp.StatusCode)
	}

	// 2. Simulate user sending /start in Telegram -> live Bot poller registers user & chat_id!
	mockTG.QueueUpdate(bot.Update{
		UpdateID: 1,
		Message: &bot.Message{
			MessageID: 1,
			From:      &bot.User{ID: 31337, FirstName: "Alex", Username: "alex", LanguageCode: "ru"},
			Chat:      bot.Chat{ID: 91337, Type: "private"},
			Text:      "/start",
		},
	})

	waitFor(t, 3*time.Second, func() bool {
		u, err := application.Store.GetUserByTelegramID(ctx, 31337)
		return err == nil && u.ChatID == 91337
	}, "bot /start registration")

	// 3. Authenticate Mini App via HMAC-SHA256 initData
	initData := auth.BuildInitDataForTesting(botToken, auth.TelegramUser{
		ID: 31337, FirstName: "Alex", Username: "alex", LanguageCode: "ru",
	}, time.Now().UTC())

	authOut := apiCall(t, baseURL, http.MethodPost, "/api/v1/auth/telegram", "", map[string]any{
		"init_data": initData,
		"timezone":  "Europe/Moscow",
	}, http.StatusOK)
	token := authOut["token"].(string)

	// 4. Create a due reminder (start_at = now) -> Scheduler & Delivery worker deliver it automatically!
	nowUnix := time.Now().UTC().Unix()
	createOut := apiCall(t, baseURL, http.MethodPost, "/api/v1/reminders", token, map[string]any{
		"title":           "Оплатить VPS",
		"description":     "Продлить сервер",
		"schedule_config": map[string]any{"type": "interval", "every": 2, "unit": "hours"},
		"timezone":        "Europe/Moscow",
		"start_at":        nowUnix,
	}, http.StatusCreated)
	remObj := createOut["reminder"].(map[string]any)
	remID := int64(remObj["id"].(float64))

	var sentEventID, sentMsgID int64
	waitFor(t, 4*time.Second, func() bool {
		evOut := apiCall(t, baseURL, http.MethodGet, "/api/v1/events?status=sent", token, nil, http.StatusOK)
		evs, _ := evOut["events"].([]any)
		if len(evs) == 0 {
			return false
		}
		ev := evs[0].(map[string]any)
		sentEventID = int64(ev["id"].(float64))
		sentMsgID = int64(ev["message_id"].(float64))
		return sentEventID > 0 && sentMsgID > 0
	}, "scheduled reminder delivery to mock Telegram")

	// 5. Simulate user pressing ✓ OK in Telegram -> Bot marks acknowledged and deletes message!
	mockTG.QueueUpdate(bot.Update{
		UpdateID: 2,
		CallbackQuery: &bot.CallbackQuery{
			ID:      "cb-e2e-ok",
			From:    bot.User{ID: 31337, FirstName: "Alex"},
			Message: &bot.Message{MessageID: sentMsgID, Chat: bot.Chat{ID: 91337}},
			Data:    fmt.Sprintf("ack:%d", sentEventID),
		},
	})

	waitFor(t, 3*time.Second, func() bool {
		evOut := apiCall(t, baseURL, http.MethodGet, "/api/v1/events?status=acknowledged", token, nil, http.StatusOK)
		evs, _ := evOut["events"].([]any)
		if len(evs) == 0 {
			return false
		}
		ev := evs[0].(map[string]any)
		return ev["delete_state"] == "deleted"
	}, "OK callback acknowledgement and message deletion")

	// Recurring reminder stays enabled!
	remCheck := apiCall(t, baseURL, http.MethodGet, fmt.Sprintf("/api/v1/reminders/%d", remID), token, nil, http.StatusOK)
	if remCheck["reminder"].(map[string]any)["enabled"] != true {
		t.Fatalf("expected recurring reminder to remain enabled")
	}

	// 6. Online backup works while WAL DB is live
	backupFile := filepath.Join(tmpDir, "backups", "e2e-backup.db")
	if err := application.Store.Backup(ctx, backupFile); err != nil {
		t.Fatalf("online backup failed: %v", err)
	}

	// 7. Graceful shutdown
	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("graceful shutdown error: %v", err)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func apiCall(t *testing.T, baseURL, method, path, token string, body any, wantStatus int) map[string]any {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, baseURL+path, rdr)
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s: got %d (%v), want %d", method, path, resp.StatusCode, out, wantStatus)
	}
	return out
}
