package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pingme/internal/auth"
	"pingme/internal/config"
	"pingme/internal/models"
	"pingme/internal/reminder"
	"pingme/internal/storage/sqlite"
)

type contextKey string

const userContextKey contextKey = "auth_user"

type Server struct {
	cfg         config.Config
	store       *sqlite.Store
	reminderSvc *reminder.Service
	staticFS    fs.FS
	limiter     *RateLimiter
	nudgeFn     func()
	logger      *slog.Logger
	nowFn       func() time.Time
}

func NewServer(
	cfg config.Config,
	store *sqlite.Store,
	reminderSvc *reminder.Service,
	staticFS fs.FS,
	nudgeFn func(),
	logger *slog.Logger,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		cfg:         cfg,
		store:       store,
		reminderSvc: reminderSvc,
		staticFS:    staticFS,
		limiter:     NewRateLimiter(cfg.RateLimitPerMinute),
		nudgeFn:     nudgeFn,
		logger:      logger,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

func (s *Server) SetClock(fn func() time.Time) {
	s.nowFn = fn
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("POST /api/v1/auth/telegram", s.handleAuthTelegram)

	mux.Handle("GET /api/v1/reminders", s.requireAuth(http.HandlerFunc(s.handleListReminders)))
	mux.Handle("POST /api/v1/reminders", s.requireAuth(http.HandlerFunc(s.handleCreateReminder)))
	mux.Handle("GET /api/v1/reminders/{id}", s.requireAuth(http.HandlerFunc(s.handleGetReminder)))
	mux.Handle("PATCH /api/v1/reminders/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateReminder)))
	mux.Handle("DELETE /api/v1/reminders/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteReminder)))
	mux.Handle("POST /api/v1/reminders/{id}/enable", s.requireAuth(http.HandlerFunc(s.handleEnableReminder)))
	mux.Handle("POST /api/v1/reminders/{id}/disable", s.requireAuth(http.HandlerFunc(s.handleDisableReminder)))
	mux.Handle("POST /api/v1/reminders/{id}/test", s.requireAuth(http.HandlerFunc(s.handleTestReminder)))

	mux.Handle("POST /api/v1/schedule/preview", s.requireAuth(http.HandlerFunc(s.handleSchedulePreview)))
	mux.Handle("GET /api/v1/events", s.requireAuth(http.HandlerFunc(s.handleListEvents)))
	mux.Handle("GET /api/v1/settings", s.requireAuth(http.HandlerFunc(s.handleGetSettings)))
	mux.Handle("PATCH /api/v1/settings", s.requireAuth(http.HandlerFunc(s.handleUpdateSettings)))

	if s.staticFS != nil {
		mux.Handle("/", s.spaHandler(s.staticFS))
	}

	return s.withMiddleware(mux)
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		if strings.HasPrefix(r.URL.Path, "/api/") {
			if !s.limiter.Allow(clientIP(r), s.nowFn()) {
				writeError(w, http.StatusTooManyRequests, "rate limit exceeded, try again in a minute")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := s.nowFn()
		var user *models.User

		authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
			tok := strings.TrimSpace(authHeader[7:])
			claims, err := auth.VerifySessionToken(s.cfg.AuthSecret, tok, now)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "invalid or expired session token")
				return
			}
			u, err := s.store.GetUserByID(r.Context(), claims.UserID)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "user not found")
				return
			}
			user = u
		} else if initData := strings.TrimSpace(r.Header.Get("X-Telegram-Init-Data")); initData != "" {
			u, err := s.authenticateInitData(r.Context(), initData, "", now)
			if err != nil {
				writeError(w, http.StatusUnauthorized, err.Error())
				return
			}
			user = u
		} else {
			writeError(w, http.StatusUnauthorized, "missing authorization")
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func userFromCtx(ctx context.Context) *models.User {
	u, _ := ctx.Value(userContextKey).(*models.User)
	return u
}

func (s *Server) authenticateInitData(ctx context.Context, rawInitData, browserTZ string, now time.Time) (*models.User, error) {
	defaultTZ := sanitizeTimezoneOrUTC(browserTZ)

	if s.cfg.DevAllowMockAuth && (rawInitData == "dev" || strings.HasPrefix(rawInitData, "dev:")) {
		tgID := int64(100001)
		if strings.HasPrefix(rawInitData, "dev:") {
			if parsed, err := strconv.ParseInt(strings.TrimPrefix(rawInitData, "dev:"), 10, 64); err == nil && parsed > 0 {
				tgID = parsed
			}
		}
		return s.store.UpsertUserFromTelegram(ctx, tgID, 0, "dev_user", "Dev User", "ru", defaultTZ, now.UTC().Unix())
	}

	tgUser, err := auth.ValidateInitData(rawInitData, s.cfg.TelegramBotToken, s.cfg.AuthMaxAge, now)
	if err != nil {
		return nil, err
	}
	lang := "ru"
	if strings.HasPrefix(strings.ToLower(tgUser.LanguageCode), "en") {
		lang = "en"
	}
	return s.store.UpsertUserFromTelegram(
		ctx,
		tgUser.ID,
		0,
		tgUser.Username,
		tgUser.FirstName,
		lang,
		defaultTZ,
		now.UTC().Unix(),
	)
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   s.nowFn().UTC().Unix(),
	})
}

func (s *Server) handleAuthTelegram(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InitData string `json:"init_data"`
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := s.nowFn()
	user, err := s.authenticateInitData(r.Context(), req.InitData, req.Timezone, now)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}

	token, err := auth.IssueSessionToken(s.cfg.AuthSecret, user.ID, user.TelegramID, s.cfg.AuthMaxAge, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not issue token")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user":  user,
	})
}

func (s *Server) handleListReminders(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	filter := strings.TrimSpace(r.URL.Query().Get("status"))
	if filter == "" {
		filter = "all"
	}
	items, err := s.reminderSvc.List(r.Context(), user, filter)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminders": items})
}

func (s *Server) handleCreateReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	var in reminder.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rem, err := s.reminderSvc.Create(r.Context(), user, in)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"reminder": rem})
}

func (s *Server) handleGetReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rem, err := s.reminderSvc.Get(r.Context(), user, id)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminder": rem})
}

func (s *Server) handleUpdateReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var in reminder.UpdateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rem, err := s.reminderSvc.Update(r.Context(), user, id, in)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminder": rem})
}

func (s *Server) handleDeleteReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.reminderSvc.Delete(r.Context(), user, id); err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleEnableReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rem, err := s.reminderSvc.SetEnabled(r.Context(), user, id, true)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminder": rem})
}

func (s *Server) handleDisableReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rem, err := s.reminderSvc.SetEnabled(r.Context(), user, id, false)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reminder": rem})
}

func (s *Server) handleTestReminder(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	id, err := parseIDParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ev, err := s.reminderSvc.TriggerTest(r.Context(), user, id)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	if s.nudgeFn != nil {
		s.nudgeFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": ev})
}

func (s *Server) handleSchedulePreview(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	var in reminder.PreviewInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	occurrences, normCfg, err := s.reminderSvc.Preview(user, in)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"occurrences":     occurrences,
		"schedule_config": normCfg,
	})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	q := r.URL.Query()
	status := strings.TrimSpace(q.Get("status"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	events, err := s.store.ListUserEvents(r.Context(), user.ID, status, limit, offset)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": user,
		"bot_connected": user.ChatID != 0,
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	user := userFromCtx(r.Context())
	var upd models.UserSettingsUpdate
	if err := decodeJSON(r, &upd); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if upd.Timezone != nil {
		tz := strings.TrimSpace(*upd.Timezone)
		if _, err := time.LoadLocation(tz); err != nil || tz == "" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid IANA timezone %q", tz))
			return
		}
		upd.Timezone = &tz
	}
	if upd.Language != nil {
		lang := strings.ToLower(strings.TrimSpace(*upd.Language))
		if lang != "ru" && lang != "en" {
			writeError(w, http.StatusBadRequest, "language must be 'ru' or 'en'")
			return
		}
		upd.Language = &lang
	}
	if upd.SnoozeMinutes != nil {
		if *upd.SnoozeMinutes < 0 || *upd.SnoozeMinutes > 1440 {
			writeError(w, http.StatusBadRequest, "snooze_minutes must be between 0 and 1440")
			return
		}
	}

	updated, err := s.store.UpdateUserSettings(r.Context(), user.ID, upd, s.nowFn().UTC().Unix())
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":      updated,
		"bot_connected": updated.ChatID != 0,
	})
}

func (s *Server) spaHandler(distFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(distFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		cleanPath := strings.TrimPrefix(r.URL.Path, "/")
		if cleanPath != "" && cleanPath != "index.html" {
			if f, err := distFS.Open(cleanPath); err == nil {
				_ = f.Close()
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// Serve index.html for root and SPA fallback routes
		indexBytes, err := fs.ReadFile(distFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}

func (s *Server) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, reminder.ErrValidation):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, reminder.ErrLimitReached):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, sqlite.ErrNotFound):
		writeError(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, sqlite.ErrForbidden):
		writeError(w, http.StatusForbidden, "access denied")
	default:
		s.logger.Error("internal api error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func parseIDParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid resource id")
	}
	return id, nil
}

func sanitizeTimezoneOrUTC(tz string) string {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "UTC"
	}
	return tz
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid json body: %v", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}
