package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr           string
	DatabasePath       string
	TelegramBotToken   string
	TelegramAPIBaseURL string
	MiniAppURL         string
	AuthSecret         string
	AuthMaxAge         time.Duration
	DevAllowMockAuth   bool
	SchedulerInterval  time.Duration
	DeliveryInterval   time.Duration
	MaxRemindersPerUsr int
	RateLimitPerMinute int
	BackupDir          string
	BackupInterval     time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:           envOr("HTTP_ADDR", ":8080"),
		DatabasePath:       envOr("DATABASE_PATH", "./data/pingme.db"),
		TelegramBotToken:   strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		TelegramAPIBaseURL: strings.TrimRight(envOr("TELEGRAM_API_BASE_URL", "https://api.telegram.org"), "/"),
		MiniAppURL:         strings.TrimSpace(os.Getenv("MINI_APP_URL")),
		AuthSecret:         strings.TrimSpace(os.Getenv("AUTH_SECRET")),
		AuthMaxAge:         envDurationOr("AUTH_MAX_AGE", 24*time.Hour),
		DevAllowMockAuth:   envBoolOr("DEV_ALLOW_MOCK_AUTH", false),
		SchedulerInterval:  envDurationOr("SCHEDULER_INTERVAL", 5*time.Second),
		DeliveryInterval:   envDurationOr("DELIVERY_INTERVAL", 2*time.Second),
		MaxRemindersPerUsr: envIntOr("MAX_REMINDERS_PER_USER", 100),
		RateLimitPerMinute: envIntOr("RATE_LIMIT_PER_MINUTE", 120),
		BackupDir:          strings.TrimSpace(os.Getenv("BACKUP_DIR")),
		BackupInterval:     envDurationOr("BACKUP_INTERVAL", 0),
	}

	if cfg.AuthSecret == "" {
		if cfg.TelegramBotToken != "" {
			cfg.AuthSecret = cfg.TelegramBotToken
		} else {
			cfg.AuthSecret = "pingme-dev-secret-do-not-use-in-prod"
		}
	}

	if cfg.SchedulerInterval <= 0 {
		return Config{}, fmt.Errorf("SCHEDULER_INTERVAL must be positive")
	}
	if cfg.DeliveryInterval <= 0 {
		return Config{}, fmt.Errorf("DELIVERY_INTERVAL must be positive")
	}
	if cfg.MaxRemindersPerUsr <= 0 {
		return Config{}, fmt.Errorf("MAX_REMINDERS_PER_USER must be positive")
	}

	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBoolOr(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envDurationOr(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}
