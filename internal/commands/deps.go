package commands

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/keyboards"
	"anayamusic/internal/middleware"
	"anayamusic/internal/music"
	"anayamusic/internal/player"
	"anayamusic/internal/voice"
)

// Deps bundles shared dependencies for all command handlers.
type Deps struct {
	Cfg       *config.Config
	DB        *database.Store
	Music     *music.Service
	Player    *player.Manager
	Voice     *voice.Manager
	Guard     *middleware.Guard
	Logger    *slog.Logger
	StartTime time.Time

	tagMu   sync.Mutex
	tagJobs map[int64]context.CancelFunc
}

// NewDeps initializes a command handler dependency bundle.
func NewDeps(
	cfg *config.Config,
	db *database.Store,
	musicSvc *music.Service,
	playerMgr *player.Manager,
	voiceMgr *voice.Manager,
	guard *middleware.Guard,
	logger *slog.Logger,
) *Deps {
	return &Deps{
		Cfg:       cfg,
		DB:        db,
		Music:     musicSvc,
		Player:    playerMgr,
		Voice:     voiceMgr,
		Guard:     guard,
		Logger:    logger,
		StartTime: time.Now(),
		tagJobs:   make(map[int64]context.CancelFunc),
	}
}

func (d *Deps) enforce(ctx context.Context, b *gotgbot.Bot, extCtx *ext.Context) bool {
	ok, reason := d.Guard.CheckAndTrack(ctx, extCtx)
	if !ok && extCtx.EffectiveMessage != nil {
		_, _ = d.replyRichCard(b, extCtx.EffectiveMessage, "⛔ Access Restricted", "<blockquote><p>"+keyboards.EscapeHTML(reason)+"</p></blockquote>", d.Cfg.BotName())
	}
	return ok
}

func (d *Deps) replyRich(b *gotgbot.Bot, msg *gotgbot.Message, rm gotgbot.InputRichMessage, refs []string, markup *gotgbot.InlineKeyboardMarkup) (*gotgbot.Message, error) {
	if msg == nil {
		return nil, nil
	}
	return keyboards.SendRichAnimated(b, msg.Chat.Id, rm, refs, msg.MessageId, markup)
}

func (d *Deps) replyRichCard(b *gotgbot.Bot, msg *gotgbot.Message, heading, bodyHTML, footer string) (*gotgbot.Message, error) {
	mk := keyboards.DefaultActionMarkup()
	return d.replyRichStatic(b, msg, keyboards.RichCardWithButtons(heading, bodyHTML, footer, mk), nil, &mk)
}

func (d *Deps) replyRichStatic(b *gotgbot.Bot, msg *gotgbot.Message, rm gotgbot.InputRichMessage, refs []string, markup *gotgbot.InlineKeyboardMarkup) (*gotgbot.Message, error) {
	if msg == nil {
		return nil, nil
	}
	return keyboards.SendRich(b, msg.Chat.Id, rm, refs, msg.MessageId, markup)
}

func (d *Deps) replyRichCardMarkup(b *gotgbot.Bot, msg *gotgbot.Message, heading, bodyHTML, footer string, mk gotgbot.InlineKeyboardMarkup) (*gotgbot.Message, error) {
	return d.replyRich(b, msg, keyboards.RichCardWithButtons(heading, bodyHTML, footer, mk), nil, &mk)
}

func (d *Deps) replyRichQuote(b *gotgbot.Bot, msg *gotgbot.Message, htmlParagraph string) (*gotgbot.Message, error) {
	return d.replyRichStatic(b, msg, gotgbot.InputRichMessage{Html: "<blockquote><p>" + htmlParagraph + "</p></blockquote>"}, nil, nil)
}

func (d *Deps) replyActionQuote(b *gotgbot.Bot, msg *gotgbot.Message, htmlParagraph string) (*gotgbot.Message, error) {
	mk := keyboards.DefaultActionMarkup()
	return d.replyRichStatic(b, msg, keyboards.RichQuoteWithButtons(htmlParagraph, mk), nil, &mk)
}

func (d *Deps) replyPlaybackQuote(b *gotgbot.Bot, msg *gotgbot.Message, htmlParagraph string) (*gotgbot.Message, error) {
	mk := keyboards.PlaybackActionMarkup()
	return d.replyRichStatic(b, msg, keyboards.RichQuoteWithButtons(htmlParagraph, mk), nil, &mk)
}

func (d *Deps) editRichCard(b *gotgbot.Bot, msg *gotgbot.Message, heading, bodyHTML, footer string, markup ...gotgbot.InlineKeyboardMarkup) error {
	if msg == nil {
		return nil
	}
	mk := keyboards.DefaultActionMarkup()
	if len(markup) > 0 && len(markup[0].InlineKeyboard) > 0 {
		mk = markup[0]
	}
	return keyboards.EditRich(b, msg, keyboards.RichCardWithButtons(heading, bodyHTML, footer, mk), mk)
}

func (d *Deps) editTrackNotFoundQuote(b *gotgbot.Bot, msg *gotgbot.Message) error {
	if msg == nil {
		return nil
	}
	mk := keyboards.DefaultActionMarkup()
	return keyboards.EditRich(b, msg, keyboards.RichQuoteWithButtons(keyboards.TrackNotFoundHTML, mk), mk)
}

func (d *Deps) replyTrackNotFoundQuote(b *gotgbot.Bot, msg *gotgbot.Message) (*gotgbot.Message, error) {
	return d.replyActionQuote(b, msg, keyboards.TrackNotFoundHTML)
}

func (d *Deps) reportTrackLookupFailure(b *gotgbot.Bot, target *gotgbot.Message, editExisting bool, op, query string, err error) {
	if err != nil {
		d.Logger.Warn(op+" failed", "query", query, "error", err)
		if music.IsConfigOrAuthError(err) {
			body := "<blockquote><p><code>" + keyboards.EscapeHTML(keyboards.SanitizeUserError(err)) + "</code></p></blockquote>"
			if editExisting {
				_ = d.editRichCard(b, target, "❌ API Error", body, d.Cfg.BotName())
			} else {
				_, _ = d.replyRichCard(b, target, "❌ API Error", body, d.Cfg.BotName())
			}
			return
		}
	}
	if editExisting {
		_ = d.editTrackNotFoundQuote(b, target)
	} else {
		_, _ = d.replyTrackNotFoundQuote(b, target)
	}
}

func (d *Deps) extractArgs(extCtx *ext.Context) string {
	args := extCtx.Args()
	if len(args) <= 1 {
		return ""
	}
	return strings.TrimSpace(strings.Join(args[1:], " "))
}

func (d *Deps) requireControlPermission(ctx context.Context, b *gotgbot.Bot, extCtx *ext.Context) bool {
	msg := extCtx.EffectiveMessage
	user := extCtx.EffectiveUser
	chat := extCtx.EffectiveChat
	if msg == nil || user == nil || chat == nil {
		return false
	}
	allowed, err := d.Guard.CanControlPlayback(ctx, b, chat.Id, user.Id)
	if err != nil {
		_, _ = d.replyRichCard(b, msg, "❌ Permission Check Failed", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return false
	}
	if !allowed {
		_, _ = d.replyActionQuote(b, msg, "🛡 <b>Admin or Auth User permission required.</b>")
		return false
	}
	return true
}

func (d *Deps) resolveTargetUserID(msg *gotgbot.Message, arg string) (int64, string) {
	if msg != nil && msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
		u := msg.ReplyToMessage.From
		return u.Id, u.FirstName
	}
	fields := strings.Fields(strings.TrimSpace(arg))
	if len(fields) > 0 {
		if id, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			return id, fmt.Sprintf("%d", id)
		}
	}
	return 0, ""
}

// SendTrackAudio downloads via ANAYA API (with cache deduplication) and sends an audio file to chatID.
func (d *Deps) SendTrackAudio(ctx context.Context, b *gotgbot.Bot, chatID int64, replyToID int64, track *music.Track) error {
	dlCtx, cancel := context.WithTimeout(ctx, d.Cfg.DownloadTimeout)
	defer cancel()

	filePath, src, err := d.Music.DownloadTrack(dlCtx, track, false)
	if err != nil {
		d.Logger.Warn("audio track download failed", "track_id", track.ID, "title", track.Title, "error", err)
		if music.IsConfigOrAuthError(err) {
			return err
		}
		return fmt.Errorf("%w: %v", player.ErrTrackNotFound, err)
	}
	track.LocalPath = filePath
	music.PopulateTrackDuration(track, d.Cfg.FFmpegPath)
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	performer := track.Artist
	if performer == "" {
		performer = d.Cfg.BotName()
	}
	_ = src

	caption := fmt.Sprintf(
		"🎵 <b>%s</b>\n<blockquote>⏱ <b>Duration:</b> %s\n⚡ <b>Quality:</b> HD Audio (%s)</blockquote>",
		keyboards.EscapeHTML(track.Title),
		keyboards.EscapeHTML(track.DurationText),
		keyboards.EscapeHTML(d.Cfg.BotName()),
	)

	opts := &gotgbot.SendAudioOpts{
		Caption:   caption,
		ParseMode: "HTML",
		Duration:  int64(track.DurationSec),
		Performer: performer,
		Title:     track.Title,
	}
	if replyToID > 0 {
		opts.ReplyParameters = &gotgbot.ReplyParameters{MessageId: replyToID}
	}

	_, err = b.SendAudio(chatID, gotgbot.InputFileByReader(filepath.Base(filePath), f), opts)
	return err
}
