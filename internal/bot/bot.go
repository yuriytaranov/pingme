package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"pingme/internal/delivery"
	"pingme/internal/models"
	"pingme/internal/storage/sqlite"
)

type Bot struct {
	client      *Client
	store       *sqlite.Store
	miniAppURL  string
	pollTimeout int
	logger      *slog.Logger
	nowFn       func() time.Time
}

func New(client *Client, store *sqlite.Store, miniAppURL string, logger *slog.Logger) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		client:      client,
		store:       store,
		miniAppURL:  strings.TrimSpace(miniAppURL),
		pollTimeout: 25,
		logger:      logger,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

func (b *Bot) SetClock(fn func() time.Time) {
	b.nowFn = fn
}

func (b *Bot) SetPollTimeout(sec int) {
	b.pollTimeout = sec
}

func (b *Bot) Run(ctx context.Context) {
	_ = b.client.SetMyCommands(ctx, []BotCommand{
		{Command: "start", Description: "Регистрация и запуск"},
		{Command: "app", Description: "Открыть Mini App"},
		{Command: "list", Description: "Активные напоминания"},
		{Command: "settings", Description: "Настройки профиля"},
		{Command: "help", Description: "Справка"},
	})
	if b.miniAppURL != "" {
		_ = b.client.SetChatMenuButton(ctx, b.miniAppURL)
	}

	var offset int64
	for {
		if ctx.Err() != nil {
			return
		}
		updates, err := b.client.GetUpdates(ctx, offset, b.pollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			b.logger.Warn("telegram getUpdates error", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}

		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			b.HandleUpdate(ctx, upd)
		}
	}
}

func (b *Bot) HandleUpdate(ctx context.Context, upd Update) {
	if upd.CallbackQuery != nil {
		b.handleCallback(ctx, upd.CallbackQuery)
		return
	}
	if upd.Message != nil {
		b.handleMessage(ctx, upd.Message)
	}
}

func (b *Bot) handleMessage(ctx context.Context, msg *Message) {
	if msg.From == nil {
		return
	}
	nowUnix := b.nowFn().UTC().Unix()
	lang := normalizeLang(msg.From.LanguageCode)

	user, err := b.store.UpsertUserFromTelegram(
		ctx,
		msg.From.ID,
		msg.Chat.ID,
		msg.From.Username,
		msg.From.FirstName,
		lang,
		"UTC",
		nowUnix,
	)
	if err != nil {
		b.logger.Error("upsert telegram user failed", "err", err)
		return
	}

	cmd := extractCommand(msg.Text)
	switch cmd {
	case "/start":
		welcome := fmt.Sprintf(
			"<b>PingMe — Set. Remind. Done.</b>\n\nПривет, %s! Уведомления подключены к этому чату.\nНажимайте <b>✓ OK</b> под напоминанием, чтобы отметить его выполненным и убрать из чата.",
			html.EscapeString(nonEmpty(msg.From.FirstName, "друг")),
		)
		_, _ = b.client.SendMessage(ctx, msg.Chat.ID, welcome, false, b.miniAppMarkup("Открыть PingMe"))

	case "/app":
		if strings.HasPrefix(b.miniAppURL, "https://") {
			_, _ = b.client.SendMessage(ctx, msg.Chat.ID, "Откройте панель управления напоминаниями:", false, b.miniAppMarkup("Напоминания"))
		} else {
			txt := "<b>Mini App</b>\n\nДля открытия внутри Telegram укажите HTTPS-адрес в переменной <code>MINI_APP_URL</code>."
			if b.miniAppURL != "" {
				txt += fmt.Sprintf("\nЛокальный адрес: <code>%s</code>", html.EscapeString(b.miniAppURL))
			}
			_, _ = b.client.SendMessage(ctx, msg.Chat.ID, txt, false, nil)
		}

	case "/list":
		rems, err := b.store.ListRemindersByUser(ctx, user.ID, "active")
		if err != nil {
			b.logger.Error("bot /list failed", "err", err)
			return
		}
		if len(rems) == 0 {
			_, _ = b.client.SendMessage(ctx, msg.Chat.ID, "У вас пока нет активных напоминаний.", false, b.miniAppMarkup("+ Напоминание"))
			return
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("<b>Активные напоминания (%d):</b>\n\n", len(rems)))
		for i, r := range rems {
			if i >= 15 {
				sb.WriteString(fmt.Sprintf("\n<i>…и ещё %d в приложении</i>", len(rems)-15))
				break
			}
			loc, err := time.LoadLocation(r.Timezone)
			if err != nil {
				loc = time.UTC
			}
			nextStr := "—"
			if r.NextRunAt != nil {
				nextStr = time.Unix(*r.NextRunAt, 0).In(loc).Format("02.01 15:04")
			}
			sb.WriteString(fmt.Sprintf("• <b>%s</b> — след.: %s (%s)\n",
				html.EscapeString(r.Title), nextStr, html.EscapeString(r.Timezone)))
		}
		_, _ = b.client.SendMessage(ctx, msg.Chat.ID, sb.String(), false, b.miniAppMarkup("Управление"))

	case "/settings":
		notifState := "Включены"
		if !user.NotificationsEnabled {
			notifState = "На паузе"
		}
		snoozeState := "Выкл"
		if user.SnoozeMinutes > 0 {
			snoozeState = fmt.Sprintf("+%d мин", user.SnoozeMinutes)
		}
		txt := fmt.Sprintf(
			"<b>Настройки профиля</b>\n\n• Часовой пояс: <code>%s</code>\n• Язык: <code>%s</code>\n• Уведомления: %s\n• Отложить: %s",
			html.EscapeString(user.Timezone),
			html.EscapeString(user.Language),
			notifState,
			snoozeState,
		)
		_, _ = b.client.SendMessage(ctx, msg.Chat.ID, txt, false, b.miniAppMarkup("Изменить настройки"))

	case "/help":
		help := "<b>Команды PingMe</b>\n\n" +
			"/start — регистрация и привязка чата\n" +
			"/app — открыть Mini App\n" +
			"/list — список активных напоминаний\n" +
			"/settings — текущие настройки\n" +
			"/help — эта справка\n\n" +
			"При нажатии <b>✓ OK</b> конкретное уведомление отмечается выполненным и удаляется из чата, а само расписание продолжает работать."
		_, _ = b.client.SendMessage(ctx, msg.Chat.ID, help, false, b.miniAppMarkup("Открыть Mini App"))

	default:
		_, _ = b.client.SendMessage(ctx, msg.Chat.ID, "Используйте /app для управления напоминаниями или /help для списка команд.", false, b.miniAppMarkup("Напоминания"))
	}
}

func (b *Bot) handleCallback(ctx context.Context, cb *CallbackQuery) {
	nowUnix := b.nowFn().UTC().Unix()
	data := strings.TrimSpace(cb.Data)

	if strings.HasPrefix(data, "ack:") {
		eventID, err := strconv.ParseInt(strings.TrimPrefix(data, "ack:"), 10, 64)
		if err != nil || eventID <= 0 {
			_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Некорректные данные кнопки", false)
			return
		}
		b.acknowledgeAndCleanup(ctx, cb, eventID, 0, nowUnix)
		return
	}

	if strings.HasPrefix(data, "snooze:") {
		parts := strings.Split(data, ":")
		if len(parts) != 3 {
			_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Некорректные данные кнопки", false)
			return
		}
		eventID, err1 := strconv.ParseInt(parts[1], 10, 64)
		mins, err2 := strconv.Atoi(parts[2])
		if err1 != nil || err2 != nil || eventID <= 0 || mins <= 0 || mins > 1440 {
			_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Некорректный интервал", false)
			return
		}
		b.acknowledgeAndCleanup(ctx, cb, eventID, mins, nowUnix)
		return
	}

	_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "", false)
}

func (b *Bot) acknowledgeAndCleanup(ctx context.Context, cb *CallbackQuery, eventID int64, snoozeMins int, nowUnix int64) {
	ack, err := b.store.AcknowledgeEvent(ctx, eventID, cb.From.ID, nowUnix)
	if errors.Is(err, sqlite.ErrForbidden) {
		_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Это уведомление принадлежит другому пользователю", true)
		return
	}
	if errors.Is(err, sqlite.ErrNotFound) {
		_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Событие не найдено", false)
		return
	}
	if err != nil {
		b.logger.Error("acknowledge event failed", "event_id", eventID, "err", err)
		_ = b.client.AnswerCallbackQuery(ctx, cb.ID, "Временная ошибка, попробуйте ещё раз", false)
		return
	}

	toastText := "✓ Выполнено"
	if snoozeMins > 0 && !ack.AlreadyAcked {
		targetTime := nowUnix + int64(snoozeMins)*60
		if _, sErr := b.store.CreateImmediateEvent(ctx, ack.Event.ReminderID, ack.Event.ChatID, targetTime, true, nowUnix); sErr == nil {
			// Set next_attempt_at to targetTime so delivery worker waits until snooze expires!
			// Note: CreateImmediateEvent sets next_attempt_at = now; update it to targetTime for snooze.
			_, _ = b.store.DB().ExecContext(ctx, `
UPDATE reminder_events SET next_attempt_at = ?
WHERE reminder_id = ? AND is_snooze = 1 AND scheduled_at >= ? AND status = 'pending'`,
				targetTime, ack.Event.ReminderID, targetTime,
			)
			toastText = fmt.Sprintf("⏰ Отложено на %d мин", snoozeMins)
		}
	}

	_ = b.client.AnswerCallbackQuery(ctx, cb.ID, toastText, false)

	// Determine chat_id and message_id to clean up in Telegram.
	chatID := ack.Event.ChatID
	var msgID int64
	if ack.Event.MessageID != nil {
		msgID = *ack.Event.MessageID
	}
	if cb.Message != nil {
		if chatID == 0 {
			chatID = cb.Message.Chat.ID
		}
		if msgID == 0 {
			msgID = cb.Message.MessageID
		}
	}
	if chatID == 0 || msgID == 0 {
		return
	}
	if ack.Event.DeleteState == models.DeleteStateDeleted || ack.Event.DeleteState == models.DeleteStateEdited {
		return
	}

	// Primary action: delete message (works for messages < 48 hours old per Telegram Bot API).
	if delErr := b.client.DeleteMessage(ctx, chatID, msgID); delErr == nil {
		_ = b.store.UpdateEventDeleteState(ctx, eventID, models.DeleteStateDeleted)
		return
	}

	// Fallback when message > 48 hours old or cannot be deleted: edit text with "✓ Выполнено" and strip keyboard.
	editedText := delivery.FormatReminderHTML(ack.Title, ack.Description) + "\n\n✓ <i>Выполнено</i>"
	emptyMarkup := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{}}
	if editErr := b.client.EditMessageText(ctx, chatID, msgID, editedText, emptyMarkup); editErr == nil {
		_ = b.store.UpdateEventDeleteState(ctx, eventID, models.DeleteStateEdited)
		return
	}

	// Even if both delete and edit failed, acknowledgement is safely persisted in SQLite.
	_ = b.store.UpdateEventDeleteState(ctx, eventID, models.DeleteStateRetained)
}

func (b *Bot) miniAppMarkup(label string) *InlineKeyboardMarkup {
	if !strings.HasPrefix(b.miniAppURL, "https://") {
		return nil
	}
	return &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			{
				{
					Text:   label,
					WebApp: &WebAppInfo{URL: b.miniAppURL},
				},
			},
		},
	}
}

func extractCommand(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return ""
	}
	cmd := fields[0]
	if idx := strings.Index(cmd, "@"); idx != -1 {
		cmd = cmd[:idx]
	}
	return strings.ToLower(cmd)
}

func normalizeLang(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if strings.HasPrefix(code, "en") {
		return "en"
	}
	return "ru"
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}
