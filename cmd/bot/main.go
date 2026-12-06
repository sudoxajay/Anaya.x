package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"anayamusic/internal/bot"
	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/music"
	"anayamusic/internal/voice"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed loading config", "error", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(cfg.LogDir, 0o755); err != nil {
		slog.Error("failed creating log directory", "error", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.DownloadDir, 0o755); err != nil {
		slog.Error("failed creating download directory", "error", err)
		os.Exit(1)
	}

	logFile, err := os.OpenFile(filepath.Join(cfg.LogDir, "anayamusic.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	var writer io.Writer = os.Stdout
	if err == nil {
		defer logFile.Close()
		writer = io.MultiWriter(os.Stdout, logFile)
	}

	logger := slog.New(slog.NewJSONHandler(writer, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)

	if err := cfg.ValidateRuntime(); err != nil {
		logger.Error("invalid runtime configuration", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(ctx, cfg.MongoURI, cfg.MongoDB, logger)
	if err != nil {
		logger.Error("mongodb connection failed", "error", err)
		os.Exit(1)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.Close(closeCtx); err != nil {
			logger.Warn("mongodb close error", "error", err)
		}
	}()

	cache := music.NewCache(cfg.CacheTTL)
	go cache.StartJanitor(ctx, cfg.DownloadDir)

	riteshClient := music.NewRiteshClient(cfg.RiteshAPIBase, cfg.RiteshAPIKey, cfg.HTTPTimeout, cfg.DownloadTimeout)
	yukiClient := music.NewYukiClient(cfg.YukiAPIPrimary, cfg.YukiAPIBackup, cfg.YukiAPIKey, cfg.HTTPTimeout, cfg.DownloadTimeout)
	musicSvc := music.NewService(riteshClient, yukiClient, cache, cfg.DownloadDir, cfg.MaxConcurrentDownloads, logger)

	voiceMgr, err := voice.NewManager(cfg, logger)
	if err != nil {
		logger.Error("voice manager initialization failed", "error", err)
		os.Exit(1)
	}

	app, err := bot.New(ctx, cfg, db, musicSvc, voiceMgr, logger)
	if err != nil {
		logger.Error("bot initialization failed", "error", err)
		os.Exit(1)
	}

	if err := app.Run(ctx); err != nil {
		logger.Error("bot exited with error", "error", err)
		os.Exit(1)
	}
}
