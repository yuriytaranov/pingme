package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"pingme/internal/api"
	"pingme/internal/bot"
	"pingme/internal/config"
	"pingme/internal/delivery"
	"pingme/internal/reminder"
	"pingme/internal/scheduler"
	"pingme/internal/storage/sqlite"
	"pingme/web"
)

type App struct {
	Config      config.Config
	Store       *sqlite.Store
	ReminderSvc *reminder.Service
	TGClient    *bot.Client
	Bot         *bot.Bot
	Scheduler   *scheduler.Scheduler
	Delivery    *delivery.Worker
	APIServer   *api.Server
	HTTPServer  *http.Server
	Logger      *slog.Logger
}

func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}

	store, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return nil, fmt.Errorf("open storage: %w", err)
	}

	distFS, err := web.DistFS()
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("load embedded frontend: %w", err)
	}

	remSvc := reminder.NewService(store, cfg.MaxRemindersPerUsr)
	sched := scheduler.New(store, cfg.SchedulerInterval, cfg.BackupDir, cfg.BackupInterval, logger)

	var tgClient *bot.Client
	var tgBot *bot.Bot
	var deliv *delivery.Worker

	if cfg.TelegramBotToken != "" {
		tgClient = bot.NewClient(cfg.TelegramAPIBaseURL, cfg.TelegramBotToken)
		tgBot = bot.New(tgClient, store, cfg.MiniAppURL, logger)
		deliv = delivery.NewWorker(store, tgClient, cfg.DeliveryInterval, logger)
	} else {
		logger.Warn("TELEGRAM_BOT_TOKEN is empty; Telegram bot polling and delivery are disabled")
	}

	nudge := func() {
		if deliv != nil {
			go deliv.ProcessOnce(context.Background(), time.Now().UTC())
		}
	}

	apiSrv := api.NewServer(cfg, store, remSvc, distFS, nudge, logger)
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	return &App{
		Config:      cfg,
		Store:       store,
		ReminderSvc: remSvc,
		TGClient:    tgClient,
		Bot:         tgBot,
		Scheduler:   sched,
		Delivery:    deliv,
		APIServer:   apiSrv,
		HTTPServer:  httpSrv,
		Logger:      logger,
	}, nil
}

func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.Config.HTTPAddr)
	if err != nil {
		_ = a.Store.Close()
		return fmt.Errorf("listen %s: %w", a.Config.HTTPAddr, err)
	}
	return a.RunWithListener(ctx, ln)
}

func (a *App) RunWithListener(ctx context.Context, ln net.Listener) error {
	defer a.Store.Close()

	bgCtx, cancelBg := context.WithCancel(ctx)
	defer cancelBg()

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.Scheduler.Run(bgCtx)
	}()

	if a.Delivery != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Delivery.Run(bgCtx)
		}()
	}

	if a.Bot != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Bot.Run(bgCtx)
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		a.Logger.Info("http server listening", "addr", ln.Addr().String())
		if err := a.HTTPServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	var serveErr error
	select {
	case <-ctx.Done():
		a.Logger.Info("shutting down gracefully")
	case err := <-errCh:
		serveErr = err
	}

	cancelBg()

	shutCtx, cancelShut := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShut()
	_ = a.HTTPServer.Shutdown(shutCtx)

	wg.Wait()
	return serveErr
}
