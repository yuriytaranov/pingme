package bot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

type RecordedCall struct {
	Method  string
	Payload map[string]any
}

// MockTelegramServer simulates Telegram Bot API over httptest.Server without requiring real bot tokens or network access.
type MockTelegramServer struct {
	Server *httptest.Server

	mu              sync.Mutex
	nextMsgID       int64
	calls           []RecordedCall
	updates         []Update
	failDelete48h   bool
	failEditToo     bool
	rateLimitNext   int
	failSendCode    int
	failSendMessage string
}

func NewMockTelegramServer() *MockTelegramServer {
	m := &MockTelegramServer{
		nextMsgID: 1000,
	}
	m.Server = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

func (m *MockTelegramServer) Close() {
	m.Server.Close()
}

func (m *MockTelegramServer) SetFailDelete48h(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failDelete48h = v
}

func (m *MockTelegramServer) SetFailEditToo(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failEditToo = v
}

func (m *MockTelegramServer) SetRateLimitNext(retryAfterSec int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rateLimitNext = retryAfterSec
}

func (m *MockTelegramServer) QueueUpdate(u Update) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updates = append(m.updates, u)
}

func (m *MockTelegramServer) Calls() []RecordedCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RecordedCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *MockTelegramServer) ResetCalls() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = nil
}

func (m *MockTelegramServer) handle(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	method := parts[len(parts)-1]

	var payload map[string]any
	_ = json.NewDecoder(r.Body).Decode(&payload)

	m.mu.Lock()
	m.calls = append(m.calls, RecordedCall{Method: method, Payload: payload})

	switch method {
	case "sendMessage":
		if m.rateLimitNext > 0 {
			ra := m.rateLimitNext
			m.rateLimitNext = 0
			m.mu.Unlock()
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"ok":          false,
				"error_code":  429,
				"description": "Too Many Requests: retry after",
				"parameters":  map[string]any{"retry_after": ra},
			})
			return
		}
		if m.failSendCode > 0 {
			code := m.failSendCode
			desc := m.failSendMessage
			m.failSendCode = 0
			m.mu.Unlock()
			writeJSON(w, code, map[string]any{
				"ok":          false,
				"error_code":  code,
				"description": desc,
			})
			return
		}
		m.nextMsgID++
		msgID := m.nextMsgID
		chatID := payload["chat_id"]
		text := payload["text"]
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"result": map[string]any{
				"message_id": msgID,
				"chat":       map[string]any{"id": chatID, "type": "private"},
				"text":       text,
			},
		})
		return

	case "deleteMessage":
		fail48 := m.failDelete48h
		m.mu.Unlock()
		if fail48 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error_code":  400,
				"description": "Bad Request: message can't be deleted for everyone",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": true})
		return

	case "editMessageText":
		failEdit := m.failEditToo
		m.mu.Unlock()
		if failEdit {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"ok":          false,
				"error_code":  400,
				"description": "Bad Request: message to edit not found",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": true})
		return

	case "getUpdates":
		offset := int64(0)
		if v, ok := payload["offset"].(float64); ok {
			offset = int64(v)
		}
		var out []Update
		var remaining []Update
		for _, u := range m.updates {
			if u.UpdateID >= offset {
				out = append(out, u)
			} else {
				remaining = append(remaining, u)
			}
		}
		m.updates = remaining
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": out})
		return

	default:
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": true})
		return
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
