package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"pingme/internal/api"
	"pingme/internal/auth"
	"pingme/internal/config"
	"pingme/internal/reminder"
	"pingme/internal/storage/sqlite"
)

func TestRESTAPIEndpointsAndSecurity(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	botToken := "999999:TEST_BOT_TOKEN_SECRET"
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	cfg := config.Config{
		TelegramBotToken:   botToken,
		AuthSecret:         "unit-test-secret",
		AuthMaxAge:         time.Hour,
		MaxRemindersPerUsr: 10,
		RateLimitPerMinute: 100,
	}

	remSvc := reminder.NewService(store, cfg.MaxRemindersPerUsr)
	remSvc.SetClock(func() time.Time { return now })

	srv := api.NewServer(cfg, store, remSvc, nil, nil, nil)
	srv.SetClock(func() time.Time { return now })
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz
	res, err := http.Get(ts.URL + "/healthz")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: status=%v err=%v", res, err)
	}
	res.Body.Close()

	// 2. Unauthenticated call rejected with 401
	res, _ = http.Get(ts.URL + "/api/v1/reminders")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 3. Authenticate Alice via valid signed initData
	aliceInit := auth.BuildInitDataForTesting(botToken, auth.TelegramUser{
		ID: 1001, FirstName: "Alice", Username: "alice", LanguageCode: "ru",
	}, now.Add(-time.Minute))

	authResp := doJSON(t, ts.URL, http.MethodPost, "/api/v1/auth/telegram", "", map[string]any{
		"init_data": aliceInit,
		"timezone":  "Europe/Moscow",
	}, http.StatusOK)
	aliceToken := authResp["token"].(string)

	// 4. Preview next 5 runs
	prevResp := doJSON(t, ts.URL, http.MethodPost, "/api/v1/schedule/preview", aliceToken, map[string]any{
		"schedule_config": map[string]any{"type": "daily", "interval": 1, "times": []string{"09:00", "19:00"}},
		"timezone":        "Europe/Moscow",
		"count":           5,
	}, http.StatusOK)
	occs := prevResp["occurrences"].([]any)
	if len(occs) != 5 {
		t.Fatalf("expected 5 preview occurrences, got %d", len(occs))
	}

	// 5. Create, Get, Update, Disable, Enable, List
	createResp := doJSON(t, ts.URL, http.MethodPost, "/api/v1/reminders", aliceToken, map[string]any{
		"title":           "Тренировка",
		"description":     "Пн, Ср, Пт",
		"schedule_config": map[string]any{"type": "weekly", "interval": 1, "weekdays": []int{1, 3, 5}, "times": []string{"19:00"}},
	}, http.StatusCreated)
	remMap := createResp["reminder"].(map[string]any)
	remID := int64(remMap["id"].(float64))

	doJSON(t, ts.URL, http.MethodGet, fmt.Sprintf("/api/v1/reminders/%d", remID), aliceToken, nil, http.StatusOK)
	doJSON(t, ts.URL, http.MethodPatch, fmt.Sprintf("/api/v1/reminders/%d", remID), aliceToken, map[string]any{
		"title": "Тренировка в зале",
	}, http.StatusOK)
	doJSON(t, ts.URL, http.MethodPost, fmt.Sprintf("/api/v1/reminders/%d/disable", remID), aliceToken, nil, http.StatusOK)
	doJSON(t, ts.URL, http.MethodPost, fmt.Sprintf("/api/v1/reminders/%d/enable", remID), aliceToken, nil, http.StatusOK)

	// 6. Resource ownership check: Bob cannot view or delete Alice's reminder!
	bobInit := auth.BuildInitDataForTesting(botToken, auth.TelegramUser{
		ID: 2002, FirstName: "Bob", Username: "bob",
	}, now)
	bobToken := doJSON(t, ts.URL, http.MethodPost, "/api/v1/auth/telegram", "", map[string]any{
		"init_data": bobInit,
	}, http.StatusOK)["token"].(string)

	doJSON(t, ts.URL, http.MethodGet, fmt.Sprintf("/api/v1/reminders/%d", remID), bobToken, nil, http.StatusForbidden)
	doJSON(t, ts.URL, http.MethodDelete, fmt.Sprintf("/api/v1/reminders/%d", remID), bobToken, nil, http.StatusForbidden)

	// 7. Settings GET & PATCH + Events GET + Alice deletes reminder
	doJSON(t, ts.URL, http.MethodGet, "/api/v1/settings", aliceToken, nil, http.StatusOK)
	doJSON(t, ts.URL, http.MethodPatch, "/api/v1/settings", aliceToken, map[string]any{
		"timezone":       "Asia/Almaty",
		"snooze_minutes": 15,
	}, http.StatusOK)
	doJSON(t, ts.URL, http.MethodGet, "/api/v1/events", aliceToken, nil, http.StatusOK)
	doJSON(t, ts.URL, http.MethodDelete, fmt.Sprintf("/api/v1/reminders/%d", remID), aliceToken, nil, http.StatusOK)
	doJSON(t, ts.URL, http.MethodGet, fmt.Sprintf("/api/v1/reminders/%d", remID), aliceToken, nil, http.StatusNotFound)
}

func doJSON(t *testing.T, baseURL, method, path, token string, body any, wantCode int) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, err := http.NewRequest(method, baseURL+path, &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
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
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s: got status %d (%v), want %d", method, path, resp.StatusCode, out, wantCode)
	}
	return out
}
