package models

import "encoding/json"

type EventStatus string

const (
	EventStatusPending      EventStatus = "pending"
	EventStatusRetry        EventStatus = "retry"
	EventStatusSent         EventStatus = "sent"
	EventStatusAcknowledged EventStatus = "acknowledged"
	EventStatusMissed       EventStatus = "missed"
	EventStatusFailed       EventStatus = "failed"
)

type DeleteState string

const (
	DeleteStateNone     DeleteState = "none"
	DeleteStateDeleted  DeleteState = "deleted"
	DeleteStateEdited   DeleteState = "edited"
	DeleteStateRetained DeleteState = "retained"
)

type User struct {
	ID                   int64  `json:"id"`
	TelegramID           int64  `json:"telegram_id"`
	ChatID               int64  `json:"chat_id"`
	Username             string `json:"username"`
	FirstName            string `json:"first_name"`
	Timezone             string `json:"timezone"`
	Language             string `json:"language"`
	NotificationsEnabled bool   `json:"notifications_enabled"`
	SnoozeMinutes        int    `json:"snooze_minutes"`
	SilentNotifications  bool   `json:"silent_notifications"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
}

type UserSettingsUpdate struct {
	Timezone             *string `json:"timezone,omitempty"`
	Language             *string `json:"language,omitempty"`
	NotificationsEnabled *bool   `json:"notifications_enabled,omitempty"`
	SnoozeMinutes        *int    `json:"snooze_minutes,omitempty"`
	SilentNotifications  *bool   `json:"silent_notifications,omitempty"`
}

type Reminder struct {
	ID             int64           `json:"id"`
	UserID         int64           `json:"user_id"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	ScheduleType   string          `json:"schedule_type"`
	ScheduleConfig json.RawMessage `json:"schedule_config"`
	Timezone       string          `json:"timezone"`
	StartAt        int64           `json:"start_at"`
	EndAt          *int64          `json:"end_at"`
	MaxRuns        *int            `json:"max_runs"`
	RunCount       int             `json:"run_count"`
	NextRunAt      *int64          `json:"next_run_at"`
	Enabled        bool            `json:"enabled"`
	DeletedAt      *int64          `json:"deleted_at,omitempty"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
}

type ReminderEvent struct {
	ID             int64       `json:"id"`
	ReminderID     int64       `json:"reminder_id"`
	ReminderTitle  string      `json:"reminder_title,omitempty"`
	ReminderDesc   string      `json:"reminder_description,omitempty"`
	ChatID         int64       `json:"chat_id"`
	ScheduledAt    int64       `json:"scheduled_at"`
	SentAt         *int64      `json:"sent_at"`
	AcknowledgedAt *int64      `json:"acknowledged_at"`
	MessageID      *int64      `json:"message_id"`
	DeleteState    DeleteState `json:"delete_state"`
	Status         EventStatus `json:"status"`
	Attempts       int         `json:"attempts"`
	NextAttemptAt  int64       `json:"next_attempt_at"`
	IsSnooze       bool        `json:"is_snooze"`
	LastError      *string     `json:"last_error"`
	CreatedAt      int64       `json:"created_at"`
}

type DeliveryTask struct {
	Event                ReminderEvent
	UserID               int64
	TelegramID           int64
	UserChatID           int64
	NotificationsEnabled bool
	SnoozeMinutes        int
	SilentNotifications  bool
	Title                string
	Description          string
	Timezone             string
}
