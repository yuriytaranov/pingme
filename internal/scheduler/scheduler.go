package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"pingme/internal/models"
	"pingme/internal/schedule"
	"pingme/internal/storage/sqlite"
)

const maxRecordedMissedPerOutage = 10

type Scheduler struct {
	store          *sqlite.Store
	interval       time.Duration
	backupDir      string
	backupInterval time.Duration
	logger         *slog.Logger
	nowFn          func() time.Time
}

func New(store *sqlite.Store, interval time.Duration, backupDir string, backupInterval time.Duration, logger *slog.Logger) *Scheduler {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		store:          store,
		interval:       interval,
		backupDir:      backupDir,
		backupInterval: backupInterval,
		logger:         logger,
		nowFn:          func() time.Time { return time.Now().UTC() },
	}
}

func (s *Scheduler) SetClock(fn func() time.Time) {
	s.nowFn = fn
}

func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	var backupCh <-chan time.Time
	if s.backupDir != "" && s.backupInterval > 0 {
		bt := time.NewTicker(s.backupInterval)
		defer bt.Stop()
		backupCh = bt.C
	}

	s.Tick(ctx, s.nowFn())

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Tick(ctx, s.nowFn())
		case <-backupCh:
			s.runAutoBackup(ctx, s.nowFn())
		}
	}
}

func (s *Scheduler) Tick(ctx context.Context, now time.Time) int {
	nowUnix := now.UTC().Unix()
	due, err := s.store.ListDueReminders(ctx, nowUnix, 100)
	if err != nil {
		s.logger.Error("scheduler list due reminders failed", "err", err)
		return 0
	}

	scheduled := 0
	for _, rem := range due {
		if ctx.Err() != nil {
			break
		}
		if err := s.processReminder(ctx, rem, nowUnix); err != nil {
			s.logger.Error("scheduler process reminder failed", "reminder_id", rem.ID, "err", err)
			continue
		}
		scheduled++
	}
	return scheduled
}

func (s *Scheduler) processReminder(ctx context.Context, rem models.Reminder, nowUnix int64) error {
	if rem.NextRunAt == nil || *rem.NextRunAt > nowUnix {
		return nil
	}

	spec, _, err := schedule.ParseAndValidate(rem.ScheduleConfig, rem.Timezone, rem.StartAt, rem.EndAt)
	if err != nil {
		// Disable corrupted schedule so it doesn't spin infinitely.
		_, _ = s.store.ScheduleReminderBatch(ctx, rem.ID, rem.UpdatedAt, nil, nil, nil, false, 0, nowUnix)
		return fmt.Errorf("invalid schedule config: %w", err)
	}
	if spec.Config.Type == schedule.TypeOnce {
		spec.StartAt = spec.OnceUnix
	}

	// Single-shot ("once") reminder: generate 1 event and immediately disable.
	if spec.Config.Type == schedule.TypeOnce {
		pending := *rem.NextRunAt
		_, err := s.store.ScheduleReminderBatch(ctx, rem.ID, rem.UpdatedAt, nil, &pending, nil, false, 1, nowUnix)
		return err
	}

	// Collect due occurrences <= nowUnix while protecting against huge downtime loops.
	var dueSlots []int64
	cur := *rem.NextRunAt

	for step := 0; step < 15; step++ {
		ts, ok := spec.NextOnOrAfter(cur)
		if !ok || ts > nowUnix {
			break
		}
		dueSlots = append(dueSlots, ts)
		cur = ts + 1
	}

	// If after 15 steps we are STILL <= nowUnix (e.g., long outage on high-frequency schedule),
	// jump close to nowUnix so we finish in O(1) iterations and capture the latest missed slots.
	if len(dueSlots) == 15 {
		if probe, ok := spec.NextOnOrAfter(cur); ok && probe <= nowUnix {
			jump := nowUnix - 24*3600
			if spec.StepSec > 0 && spec.StepSec*12 > 24*3600 {
				jump = nowUnix - spec.StepSec*12
			}
			if jump > cur {
				cur = jump
			}
			for step := 0; step < 200; step++ {
				ts, ok := spec.NextOnOrAfter(cur)
				if !ok || ts > nowUnix {
					break
				}
				dueSlots = append(dueSlots, ts)
				if len(dueSlots) > maxRecordedMissedPerOutage+1 {
					dueSlots = dueSlots[len(dueSlots)-(maxRecordedMissedPerOutage+1):]
				}
				cur = ts + 1
			}
		}
	}

	// Fallback if *rem.NextRunAt was slightly before a recalculated slot > nowUnix.
	if len(dueSlots) == 0 {
		dueSlots = append(dueSlots, *rem.NextRunAt)
	}

	latestDue := dueSlots[len(dueSlots)-1]
	var missed []int64
	if len(dueSlots) > 1 {
		prev := dueSlots[:len(dueSlots)-1]
		if len(prev) > maxRecordedMissedPerOutage {
			prev = prev[len(prev)-maxRecordedMissedPerOutage:]
		}
		missed = prev
	}

	newRunCount := rem.RunCount + 1
	enabled := true
	var nextRun *int64

	if rem.MaxRuns != nil && newRunCount >= *rem.MaxRuns {
		enabled = false
		nextRun = nil
	} else {
		if nr, ok := spec.NextOnOrAfter(latestDue + 1); ok {
			nextRun = &nr
		} else {
			enabled = false
			nextRun = nil
		}
	}

	_, err = s.store.ScheduleReminderBatch(
		ctx,
		rem.ID,
		rem.UpdatedAt,
		missed,
		&latestDue,
		nextRun,
		enabled,
		1,
		nowUnix,
	)
	return err
}

func (s *Scheduler) runAutoBackup(ctx context.Context, now time.Time) {
	name := fmt.Sprintf("pingme-%s.db", now.UTC().Format("20060102-150405"))
	dest := filepath.Join(s.backupDir, name)
	if err := s.store.Backup(ctx, dest); err != nil {
		s.logger.Error("scheduled backup failed", "dest", dest, "err", err)
		return
	}
	s.logger.Info("scheduled backup completed", "dest", dest)
}
