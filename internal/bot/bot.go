package bot

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/callbacks"
	"anayamusic/internal/commands"
	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/handlers"
	"anayamusic/internal/keyboards"
	"anayamusic/internal/middleware"
	"anayamusic/internal/music"
	"anayamusic/internal/player"
	"anayamusic/internal/voice"
)

// App encapsulates the Telegram bot client, dispatcher, updater, and runtime managers.
type App struct {
	cfg     *config.Config
	bot     *gotgbot.Bot
	updater *ext.Updater
	player  *player.Manager
	logger  *slog.Logger
}

// New initializes the Telegram bot client, dynamically resolves the bot's own
// name & username from Telegram GetMe(), and wires all handlers.
func New(
	rootCtx context.Context,
	cfg *config.Config,
	db *database.Store,
	musicSvc *music.Service,
	voiceMgr *voice.Manager,
	logger *slog.Logger,
) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.LogDir != "" {
		keyboards.InitFileIDCache(filepath.Join(cfg.LogDir, "rich_file_ids.json"))
	}

	tgBot, err := gotgbot.NewBot(cfg.BotToken, &gotgbot.BotOpts{
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{
				Timeout: 65 * time.Second,
				Transport: &http.Transport{
					MaxIdleConns:        32,
					MaxIdleConnsPerHost: 16,
					IdleConnTimeout:     60 * time.Second,
				},
			},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				Timeout: 30 * time.Second,
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create telegram bot: %w", err)
	}

	me, err := tgBot.GetMe(nil)
	if err != nil {
		return nil, fmt.Errorf("telegram GetMe: %w", err)
	}
	cfg.SetBotIdentity(me.Id, me.FirstName, me.Username)
	logger.Info("authenticated telegram bot",
		"bot_id", me.Id,
		"bot_name", cfg.BotName(),
		"bot_username", "@"+cfg.BotUsername(),
		"guest_mode", me.SupportsGuestQueries,
	)
	if !me.SupportsGuestQueries {
		logger.Warn("telegram guest mode is disabled in @BotFather (SupportsGuestQueries=false); enable Bot Settings -> Guest Mode in @BotFather to receive @mentions outside groups")
	}

	_, _ = tgBot.SetMyCommands([]gotgbot.BotCommand{
		{Command: "start", Description: "Open welcome panel"},
		{Command: "help", Description: "Show interactive help menu"},
		{Command: "play", Description: "Play song in Voice Chat"},
		{Command: "playforce", Description: "Interrupt and play song immediately"},
		{Command: "vplay", Description: "Play video in Voice Chat"},
		{Command: "vplayforce", Description: "Interrupt and play video immediately"},
		{Command: "song", Description: "Download MP3 audio"},
		{Command: "lyrics", Description: "Fetch song lyrics"},
		{Command: "pause", Description: "Pause playback"},
		{Command: "resume", Description: "Resume playback"},
		{Command: "skip", Description: "Skip current track"},
		{Command: "stop", Description: "Stop playback and leave VC"},
		{Command: "queue", Description: "Show playback queue"},
		{Command: "shuffle", Description: "Shuffle queued tracks"},
		{Command: "seek", Description: "Seek forward N seconds"},
		{Command: "loop", Description: "Toggle loop off/track/queue"},
		{Command: "autoplay", Description: "Toggle autoplay recommendations"},
		{Command: "speed", Description: "Adjust playback speed (0.5-2.0)"},
		{Command: "ping", Description: "Check bot latency & health"},
		{Command: "stats", Description: "Show bot statistics"},
	}, nil)

	guard := middleware.NewGuard(cfg, db, logger)
	playerMgr := player.NewManager(rootCtx, cfg, db, musicSvc, voiceMgr, tgBot, logger)
	cmdDeps := commands.NewDeps(cfg, db, musicSvc, playerMgr, voiceMgr, guard, logger)
	cbHandler := callbacks.NewHandler(cfg, db, guard, musicSvc, playerMgr, voiceMgr, logger)

	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{
		Logger: logger,
		Error: func(_ *gotgbot.Bot, _ *ext.Context, err error) ext.DispatcherAction {
			logger.Error("handler error", "error", err)
			return ext.DispatcherActionNoop
		},
		MaxRoutines: ext.DefaultMaxRoutines,
	})
	handlers.Register(dispatcher, cmdDeps, cbHandler)

	updater := ext.NewUpdater(dispatcher, &ext.UpdaterOpts{
		Logger: logger,
	})

	return &App{
		cfg:     cfg,
		bot:     tgBot,
		updater: updater,
		player:  playerMgr,
		logger:  logger,
	}, nil
}

// Run starts long-polling and blocks until ctx is cancelled, then shuts down cleanly.
func (a *App) Run(ctx context.Context) error {
	err := a.updater.StartPolling(a.bot, &ext.PollingOpts{
		DropPendingUpdates:    true,
		EnableWebhookDeletion: true,
		GetUpdatesOpts: &gotgbot.GetUpdatesOpts{
			Timeout: 10,
			AllowedUpdates: []string{
				gotgbot.UpdateTypeMessage,
				gotgbot.UpdateTypeEditedMessage,
				gotgbot.UpdateTypeChannelPost,
				gotgbot.UpdateTypeEditedChannelPost,
				gotgbot.UpdateTypeCallbackQuery,
				gotgbot.UpdateTypeInlineQuery,
				gotgbot.UpdateTypeChosenInlineResult,
				gotgbot.UpdateTypeMyChatMember,
				gotgbot.UpdateTypeChatMember,
				gotgbot.UpdateTypeGuestMessage,
			},
			RequestOpts: &gotgbot.RequestOpts{
				Timeout: 15 * time.Second,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("start polling: %w", err)
	}

	a.logger.Info("bot polling started", "bot", a.cfg.BotName(), "owner_id", a.cfg.OwnerID)

	<-ctx.Done()
	a.logger.Info("shutting down bot...")
	keyboards.StopAllColorAnimations()
	a.player.Shutdown()
	if err := a.updater.Stop(); err != nil {
		a.logger.Warn("updater stop error", "error", err)
	}
	return nil
}
