package reminder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"pingme/internal/models"
	"pingme/internal/schedule"
	"pingme/internal/storage/sqlite"
)

var (
	ErrValidation   = errors.New("validation error")
	ErrLimitReached = errors.New("reminder limit reached")
)

type Service struct {
	store        *sqlite.Store
	maxReminders int
	nowFn        func() time.Time
}

type CreateInput struct {
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	ScheduleConfig json.RawMessage `json:"schedule_config"`
	Timezone       string          `json:"timezone"`
	StartAt        *int64          `json:"start_at"`
	EndAt          *int64          `json:"end_at"`
	MaxRuns        *int            `json:"max_runs"`
	Enabled        *bool           `json:"enabled"`
}

type UpdateInput struct {
	Title          *string          `json:"title"`
	Description    *string          `json:"description"`
	ScheduleConfig *json.RawMessage `json:"schedule_config"`
	Timezone       *string          `json:"timezone"`
	StartAt        *int64           `json:"start_at"`
	ClearEndAt     bool             `json:"clear_end_at"`
	EndAt          *int64           `json:"end_at"`
	ClearMaxRuns   bool             `json:"clear_max_runs"`
	MaxRuns        *int             `json:"max_runs"`
	Enabled        *bool            `json:"enabled"`
}

type PreviewInput struct {
	ScheduleConfig json.RawMessage `json:"schedule_config"`
	Timezone       string          `json:"timezone"`
	StartAt        *int64          `json:"start_at"`
	EndAt          *int64          `json:"end_at"`
	MaxRuns        *int            `json:"max_runs"`
	Count          int             `json:"count"`
}

func NewService(store *sqlite.Store, maxReminders int) *Service {
	if maxReminders <= 0 {
		maxReminders = 100
	}
	return &Service{
		store:        store,
		maxReminders: maxReminders,
		nowFn:        func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) SetClock(fn func() time.Time) {
	s.nowFn = fn
}

func (s *Service) Create(ctx context.Context, user *models.User, in CreateInput) (*models.Reminder, error) {
	cnt, err := s.store.CountRemindersByUser(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	if cnt >= s.maxReminders {
		return nil, fmt.Errorf("%w: maximum %d reminders per user", ErrLimitReached, s.maxReminders)
	}

	title := strings.TrimSpace(in.Title)
	desc := strings.TrimSpace(in.Description)
	if err := validateText(title, desc); err != nil {
		return nil, err
	}
	if in.MaxRuns != nil && *in.MaxRuns <= 0 {
		return nil, fmt.Errorf("%w: max_runs must be > 0", ErrValidation)
	}

	now := s.nowFn().UTC().Unix()
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = user.Timezone
	}
	if tz == "" {
		tz = "UTC"
	}

	startAt := now
	if in.StartAt != nil && *in.StartAt > 0 {
		startAt = *in.StartAt
	}

	spec, normCfg, err := schedule.ParseAndValidate(in.ScheduleConfig, tz, startAt, in.EndAt)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	if spec.Config.Type == schedule.TypeOnce {
		startAt = spec.OnceUnix
		spec.StartAt = startAt
		if spec.OnceUnix < now-60 {
			return nil, fmt.Errorf("%w: once datetime must not be in the past", ErrValidation)
		}
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var nextRunAt *int64
	if enabled {
		cand := now
		if spec.Config.Type == schedule.TypeOnce && spec.OnceUnix < now {
			cand = spec.OnceUnix
		}
		if nr, ok := spec.NextOnOrAfter(cand); ok {
			nextRunAt = &nr
		} else {
			return nil, fmt.Errorf("%w: schedule has no upcoming occurrences within configured bounds", ErrValidation)
		}
	}

	rem := &models.Reminder{
		UserID:         user.ID,
		Title:          title,
		Description:    desc,
		ScheduleType:   spec.Config.Type,
		ScheduleConfig: normCfg,
		Timezone:       tz,
		StartAt:        startAt,
		EndAt:          in.EndAt,
		MaxRuns:        in.MaxRuns,
		RunCount:       0,
		NextRunAt:      nextRunAt,
		Enabled:        enabled,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	return s.store.CreateReminder(ctx, rem)
}

func (s *Service) Update(ctx context.Context, user *models.User, id int64, in UpdateInput) (*models.Reminder, error) {
	existing, err := s.store.GetReminderForUser(ctx, id, user.ID)
	if err != nil {
		return nil, err
	}

	if in.Title != nil {
		existing.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		existing.Description = strings.TrimSpace(*in.Description)
	}
	if err := validateText(existing.Title, existing.Description); err != nil {
		return nil, err
	}

	if in.Timezone != nil && strings.TrimSpace(*in.Timezone) != "" {
		existing.Timezone = strings.TrimSpace(*in.Timezone)
	}
	if in.StartAt != nil && *in.StartAt > 0 {
		existing.StartAt = *in.StartAt
	}
	if in.ClearEndAt {
		existing.EndAt = nil
	} else if in.EndAt != nil {
		existing.EndAt = in.EndAt
	}
	if in.ClearMaxRuns {
		existing.MaxRuns = nil
	} else if in.MaxRuns != nil {
		if *in.MaxRuns <= 0 {
			return nil, fmt.Errorf("%w: max_runs must be > 0", ErrValidation)
		}
		existing.MaxRuns = in.MaxRuns
	}
	if in.ScheduleConfig != nil {
		existing.ScheduleConfig = *in.ScheduleConfig
	}
	if in.Enabled != nil {
		existing.Enabled = *in.Enabled
	}

	now := s.nowFn().UTC().Unix()
	spec, normCfg, err := schedule.ParseAndValidate(existing.ScheduleConfig, existing.Timezone, existing.StartAt, existing.EndAt)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if spec.Config.Type == schedule.TypeOnce {
		existing.StartAt = spec.OnceUnix
		spec.StartAt = spec.OnceUnix
	}
	existing.ScheduleType = spec.Config.Type
	existing.ScheduleConfig = normCfg

	if existing.Enabled {
		cand := now
		if spec.Config.Type == schedule.TypeOnce && spec.OnceUnix >= now-60 && spec.OnceUnix < now {
			cand = spec.OnceUnix
		}
		if nr, ok := spec.NextOnOrAfter(cand); ok {
			existing.NextRunAt = &nr
		} else {
			existing.NextRunAt = nil
			existing.Enabled = false
		}
	} else {
		existing.NextRunAt = nil
	}

	existing.UpdatedAt = now
	return s.store.UpdateReminder(ctx, existing)
}

func (s *Service) SetEnabled(ctx context.Context, user *models.User, id int64, enabled bool) (*models.Reminder, error) {
	rem, err := s.store.GetReminderForUser(ctx, id, user.ID)
	if err != nil {
		return nil, err
	}
	now := s.nowFn().UTC().Unix()

	var nextRunAt *int64
	if enabled {
		if rem.MaxRuns != nil && rem.RunCount >= *rem.MaxRuns {
			return nil, fmt.Errorf("%w: reminder has already reached max_runs (%d); edit max_runs to re-enable", ErrValidation, *rem.MaxRuns)
		}
		spec, _, err := schedule.ParseAndValidate(rem.ScheduleConfig, rem.Timezone, rem.StartAt, rem.EndAt)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		cand := now
		if spec.Config.Type == schedule.TypeOnce && spec.OnceUnix >= now-60 && spec.OnceUnix < now {
			cand = spec.OnceUnix
		}
		nr, ok := spec.NextOnOrAfter(cand)
		if !ok {
			return nil, fmt.Errorf("%w: schedule has no future occurrences; update schedule or end date first", ErrValidation)
		}
		nextRunAt = &nr
	}

	return s.store.SetReminderEnabled(ctx, id, user.ID, enabled, nextRunAt, now)
}

func (s *Service) Delete(ctx context.Context, user *models.User, id int64) error {
	return s.store.SoftDeleteReminder(ctx, id, user.ID, s.nowFn().UTC().Unix())
}

func (s *Service) Get(ctx context.Context, user *models.User, id int64) (*models.Reminder, error) {
	return s.store.GetReminderForUser(ctx, id, user.ID)
}

func (s *Service) List(ctx context.Context, user *models.User, filter string) ([]models.Reminder, error) {
	return s.store.ListRemindersByUser(ctx, user.ID, filter)
}

func (s *Service) Preview(user *models.User, in PreviewInput) ([]int64, json.RawMessage, error) {
	now := s.nowFn().UTC().Unix()
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" && user != nil {
		tz = user.Timezone
	}
	if tz == "" {
		tz = "UTC"
	}
	startAt := now
	if in.StartAt != nil && *in.StartAt > 0 {
		startAt = *in.StartAt
	}
	spec, normCfg, err := schedule.ParseAndValidate(in.ScheduleConfig, tz, startAt, in.EndAt)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if spec.Config.Type == schedule.TypeOnce {
		spec.StartAt = spec.OnceUnix
	}
	cnt := in.Count
	if cnt <= 0 || cnt > 20 {
		cnt = 5
	}
	from := now
	if spec.Config.Type == schedule.TypeOnce && spec.OnceUnix >= now-60 && spec.OnceUnix < now {
		from = spec.OnceUnix
	}
	return spec.Preview(from, cnt, in.MaxRuns), normCfg, nil
}

func (s *Service) TriggerTest(ctx context.Context, user *models.User, id int64) (*models.ReminderEvent, error) {
	rem, err := s.store.GetReminderForUser(ctx, id, user.ID)
	if err != nil {
		return nil, err
	}
	if user.ChatID == 0 {
		return nil, fmt.Errorf("%w: open the Telegram bot and send /start before sending test notifications", ErrValidation)
	}
	now := s.nowFn().UTC().Unix()
	return s.store.CreateImmediateEvent(ctx, rem.ID, user.ChatID, now, false, now)
}

func validateText(title, desc string) error {
	if title == "" {
		return fmt.Errorf("%w: title is required", ErrValidation)
	}
	if utf8.RuneCountInString(title) > 200 {
		return fmt.Errorf("%w: title must be at most 200 characters", ErrValidation)
	}
	if utf8.RuneCountInString(desc) > 2000 {
		return fmt.Errorf("%w: description must be at most 2000 characters", ErrValidation)
	}
	return nil
}
