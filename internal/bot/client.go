package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"pingme/internal/delivery"
)

type APIError struct {
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	RetryAfter  int    `json:"retry_after"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram api %d: %s", e.ErrorCode, e.Description)
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters,omitempty"`
}

type WebAppInfo struct {
	URL string `json:"url"`
}

type InlineKeyboardButton struct {
	Text         string      `json:"text"`
	CallbackData string      `json:"callback_data,omitempty"`
	WebApp       *WebAppInfo `json:"web_app,omitempty"`
}

type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

type User struct {
	ID           int64  `json:"id"`
	IsBot        bool   `json:"is_bot"`
	FirstName    string `json:"first_name"`
	Username     string `json:"username"`
	LanguageCode string `json:"language_code"`
}

type Chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type Message struct {
	MessageID int64  `json:"message_id"`
	From      *User  `json:"from,omitempty"`
	Chat      Chat   `json:"chat"`
	Date      int64  `json:"date"`
	Text      string `json:"text,omitempty"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data,omitempty"`
}

type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message,omitempty"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

func NewClient(baseURL, token string) *Client {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	return &Client{
		baseURL: baseURL,
		token:   token,
		httpClient: &http.Client{
			Timeout: 40 * time.Second,
		},
	}
}

func (c *Client) call(ctx context.Context, method string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("marshal %s: %w", method, err)
		}
		bodyReader = bytes.NewReader(b)
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", c.baseURL, c.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}

	var env apiResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("telegram %s status %d: invalid json", method, resp.StatusCode)
	}
	if !env.OK {
		apiErr := &APIError{
			ErrorCode:   env.ErrorCode,
			Description: env.Description,
		}
		if apiErr.ErrorCode == 0 {
			apiErr.ErrorCode = resp.StatusCode
		}
		if env.Parameters != nil {
			apiErr.RetryAfter = env.Parameters.RetryAfter
		}
		return apiErr
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

// SendReminderMessage implements delivery.Sender.
func (c *Client) SendReminderMessage(ctx context.Context, chatID int64, htmlText string, silent bool, eventID int64, snoozeMinutes int) (int64, error) {
	row := []InlineKeyboardButton{
		{
			Text:         "✓ OK",
			CallbackData: fmt.Sprintf("ack:%d", eventID),
		},
	}
	if snoozeMinutes > 0 {
		row = append(row, InlineKeyboardButton{
			Text:         fmt.Sprintf("⏰ +%d мин", snoozeMinutes),
			CallbackData: fmt.Sprintf("snooze:%d:%d", eventID, snoozeMinutes),
		})
	}
	markup := &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{row},
	}

	msg, err := c.SendMessage(ctx, chatID, htmlText, silent, markup)
	if err != nil {
		if apiErr, ok := err.(*APIError); ok {
			if apiErr.ErrorCode == 429 {
				ra := time.Duration(apiErr.RetryAfter) * time.Second
				if ra <= 0 {
					ra = 5 * time.Second
				}
				return 0, &delivery.SendError{Temporary: true, RetryAfter: ra, Err: apiErr}
			}
			if apiErr.ErrorCode >= 500 {
				return 0, &delivery.SendError{Temporary: true, Err: apiErr}
			}
			return 0, &delivery.SendError{Temporary: false, Err: apiErr}
		}
		return 0, &delivery.SendError{Temporary: true, Err: err}
	}
	return msg.MessageID, nil
}

func (c *Client) SendMessage(ctx context.Context, chatID int64, htmlText string, silent bool, markup *InlineKeyboardMarkup) (*Message, error) {
	payload := map[string]any{
		"chat_id":              chatID,
		"text":                 htmlText,
		"parse_mode":           "HTML",
		"disable_notification": silent,
	}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	var msg Message
	if err := c.call(ctx, "sendMessage", payload, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

func (c *Client) AnswerCallbackQuery(ctx context.Context, callbackQueryID, text string, showAlert bool) error {
	payload := map[string]any{
		"callback_query_id": callbackQueryID,
		"show_alert":        showAlert,
	}
	if text != "" {
		payload["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", payload, nil)
}

func (c *Client) DeleteMessage(ctx context.Context, chatID, messageID int64) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	}
	return c.call(ctx, "deleteMessage", payload, nil)
}

func (c *Client) EditMessageText(ctx context.Context, chatID, messageID int64, htmlText string, markup *InlineKeyboardMarkup) error {
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       htmlText,
		"parse_mode": "HTML",
	}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return c.call(ctx, "editMessageText", payload, nil)
}

func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}
	var updates []Update
	if err := c.call(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

func (c *Client) SetMyCommands(ctx context.Context, commands []BotCommand) error {
	return c.call(ctx, "setMyCommands", map[string]any{"commands": commands}, nil)
}

func (c *Client) SetChatMenuButton(ctx context.Context, miniAppURL string) error {
	if !strings.HasPrefix(miniAppURL, "https://") {
		return nil
	}
	payload := map[string]any{
		"menu_button": map[string]any{
			"type":    "web_app",
			"text":    "Напоминания",
			"web_app": map[string]any{"url": miniAppURL},
		},
	}
	return c.call(ctx, "setChatMenuButton", payload, nil)
}
