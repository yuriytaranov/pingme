package delivery

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"sync"
	"time"

	"pingme/internal/models"
	"pingme/internal/storage/sqlite"
)

const MaxAttempts = 6

var backoffSchedule = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	45 * time.Second,
	2 * time.Minute,
	5 * time.Minute,
}

type SendError struct {
	Temporary  bool
	RetryAfter time.Duration
	Err        error
}

func (e *SendError) Error() string {
	return e.Err.Error()
}

func (e *SendError) Unwrap() error {
	return e.Err
}

type Sender interface {
	SendReminderMessage(ctx context.Context, chatID int64, htmlText string, silent bool, eventID int64, snoozeMinutes int) (messageID int64, err error)
}

type Worker struct {
	mu       sync.Mutex
	store    *sqlite.Store
	sender   Sender
	interval time.Duration
	logger   *slog.Logger
	nowFn    func() time.Time
}

func NewWorker(store *sqlite.Store, sender Sender, interval time.Duration, logger *slog.Logger) *Worker {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Worker{
		store:    store,
		sender:   sender,
		interval: interval,
		logger:   logger,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
}

func (w *Worker) SetClock(fn func() time.Time) {
	w.nowFn = fn
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	w.ProcessOnce(ctx, w.nowFn())
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.ProcessOnce(ctx, w.nowFn())
		}
	}
}

func (w *Worker) ProcessOnce(ctx context.Context, now time.Time) int {
	if w.sender == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	nowUnix := now.UTC().Unix()
	tasks, err := w.store.ListDueDeliveryTasks(ctx, nowUnix, 50)
	if err != nil {
		w.logger.Error("delivery list due tasks failed", "err", err)
		return 0
	}

	processed := 0
	for _, t := range tasks {
		if ctx.Err() != nil {
			break
		}
		processed++
		w.deliverTask(ctx, t, nowUnix)
	}
	return processed
}

func (w *Worker) deliverTask(ctx context.Context, t models.DeliveryTask, nowUnix int64) {
	if !t.NotificationsEnabled {
		_ = w.store.MarkEventFailed(ctx, t.Event.ID, t.Event.Attempts+1, "notifications disabled in user settings")
		return
	}

	chatID := t.Event.ChatID
	if chatID == 0 {
		chatID = t.UserChatID
	}
	if chatID == 0 {
		_ = w.store.MarkEventFailed(ctx, t.Event.ID, t.Event.Attempts+1, "user has not started bot (/start required)")
		return
	}

	text := FormatReminderHTML(t.Title, t.Description)
	msgID, err := w.sender.SendReminderMessage(ctx, chatID, text, t.SilentNotifications, t.Event.ID, t.SnoozeMinutes)
	if err == nil {
		if mErr := w.store.MarkEventSent(ctx, t.Event.ID, chatID, msgID, nowUnix); mErr != nil {
			w.logger.Error("mark event sent failed", "event_id", t.Event.ID, "err", mErr)
		}
		return
	}

	attempt := t.Event.Attempts + 1
	var sErr *SendError
	if errors.As(err, &sErr) {
		if !sErr.Temporary {
			_ = w.store.MarkEventFailed(ctx, t.Event.ID, attempt, sErr.Error())
			return
		}
		if attempt >= MaxAttempts {
			_ = w.store.MarkEventFailed(ctx, t.Event.ID, attempt, fmt.Sprintf("max attempts (%d) reached: %v", MaxAttempts, sErr))
			return
		}
		delay := backoffForAttempt(attempt)
		if sErr.RetryAfter > 0 {
			delay = sErr.RetryAfter + time.Second
		}
		nextAt := nowUnix + int64(delay.Seconds())
		_ = w.store.MarkEventRetry(ctx, t.Event.ID, attempt, nextAt, sErr.Error())
		return
	}

	// Treat unknown errors as temporary up to MaxAttempts.
	if attempt >= MaxAttempts {
		_ = w.store.MarkEventFailed(ctx, t.Event.ID, attempt, err.Error())
		return
	}
	nextAt := nowUnix + int64(backoffForAttempt(attempt).Seconds())
	_ = w.store.MarkEventRetry(ctx, t.Event.ID, attempt, nextAt, err.Error())
}

func backoffForAttempt(attempt int) time.Duration {
	idx := attempt - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(backoffSchedule) {
		idx = len(backoffSchedule) - 1
	}
	return backoffSchedule[idx]
}

func FormatReminderHTML(title, description string) string {
	t := html.EscapeString(title)
	if description == "" {
		return fmt.Sprintf("<b>%s</b>", t)
	}
	return fmt.Sprintf("<b>%s</b>\n\n%s", t, html.EscapeString(description))
}
