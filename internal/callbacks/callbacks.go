package callbacks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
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

// Handler routes all inline keyboard and Rich Button callback queries.
type Handler struct {
	Cfg       *config.Config
	DB        *database.Store
	Guard     *middleware.Guard
	Music     *music.Service
	Player    *player.Manager
	Voice     *voice.Manager
	Logger    *slog.Logger
	StartTime time.Time
}

// NewHandler creates a callback router.
func NewHandler(
	cfg *config.Config,
	db *database.Store,
	guard *middleware.Guard,
	musicSvc *music.Service,
	playerMgr *player.Manager,
	voiceMgr *voice.Manager,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		Cfg:       cfg,
		DB:        db,
		Guard:     guard,
		Music:     musicSvc,
		Player:    playerMgr,
		Voice:     voiceMgr,
		Logger:    logger,
		StartTime: time.Now(),
	}
}

// Handle dispatches callback queries for help:*, cmd:*, dev:info, source:contact, player:*, and song:pick:*.
func (h *Handler) Handle(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	if cq == nil {
		return nil
	}
	bgCtx := context.Background()
	if ok, reason := h.Guard.CheckAndTrack(bgCtx, ctx); !ok {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: reason, ShowAlert: true})
		return ext.EndGroups
	}

	data := cq.Data
	switch {
	case data == "dev:info":
		return h.handleDevInfo(b, cq)
	case data == "web:soon":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      "WEBSITE BN RHA HAI",
			ShowAlert: true,
		})
		return ext.EndGroups
	case data == "source:contact":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      "✦ ᴀᴊᴀʏ ᴋᴏ ᴍꜱɢ ᴋᴀʀᴏ ✦",
			ShowAlert: true,
		})
		return ext.EndGroups
	case strings.HasPrefix(data, "help:"):
		return h.handleHelp(b, ctx, cq)
	case strings.HasPrefix(data, "cmd:"):
		return h.handleCommandLink(bgCtx, b, ctx, cq)
	case strings.HasPrefix(data, "player:"):
		return h.handlePlayer(bgCtx, b, ctx, cq)
	case strings.HasPrefix(data, "song:pick:"):
		return h.handleSongPick(bgCtx, b, ctx, cq)
	default:
		_, _ = cq.Answer(b, nil)
		return nil
	}
}

func (h *Handler) handleDevInfo(b *gotgbot.Bot, cq *gotgbot.CallbackQuery) error {
	ownerID := h.Cfg.OwnerIDText()
	icon := keyboards.IconText(h.Cfg, "id")
	text := fmt.Sprintf("%s Developer ID: %s", icon, ownerID)
	if h.Cfg.OwnerID <= 0 {
		text = icon + " Developer ID is not configured yet in .env (OWNER_ID)."
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
		Text:      text,
		ShowAlert: true,
	})
	return ext.EndGroups
}

func (h *Handler) handleHelp(b *gotgbot.Bot, ctx *ext.Context, cq *gotgbot.CallbackQuery) error {
	data := cq.Data
	if cq.Message == nil && cq.InlineMessageId == "" {
		_, _ = cq.Answer(b, nil)
		return ext.EndGroups
	}

	switch {
	case data == "help:exit":
		_, _ = cq.Answer(b, nil)
		if cq.Message != nil {
			keyboards.StopColorAnimation(cq.Message.GetChat().Id, cq.Message.GetMessageId())
			_, _ = cq.Message.Delete(b, nil)
		} else if cq.InlineMessageId != "" {
			var uid int64
			var fname string
			if ctx.EffectiveUser != nil {
				uid = ctx.EffectiveUser.Id
				fname = ctx.EffectiveUser.FirstName
			}
			_, noMedia, _ := keyboards.StartGuestRichVariants(h.Cfg, uid, fname)
			_ = keyboards.EditInlineGuestRich(b, h.Cfg, cq.InlineMessageId, noMedia, keyboards.GuestStartMarkup(h.Cfg))
		}
		return ext.EndGroups

	case data == "help:home":
		_, _ = cq.Answer(b, nil)
		user := ctx.EffectiveUser
		var uid int64
		var fname string
		if user != nil {
			uid = user.Id
			fname = user.FirstName
		}
		if cq.Message == nil {
			_, noMedia, _ := keyboards.StartGuestRichVariants(h.Cfg, uid, fname)
			if err := keyboards.EditInlineGuestRich(b, h.Cfg, cq.InlineMessageId, noMedia, keyboards.GuestStartMarkup(h.Cfg)); err != nil {
				h.Logger.Debug("edit inline help home failed", "error", err)
			}
			return ext.EndGroups
		}
		rm, refs, cleanup := keyboards.StartRichMessage(h.Cfg, uid, fname)
		defer cleanup()
		if err := h.editOrReplaceRich(b, cq.Message, rm, keyboards.StartMarkup(h.Cfg), refs); err != nil {
			h.Logger.Debug("edit help home failed", "error", err)
		}
		return ext.EndGroups

	case strings.HasPrefix(data, "help:page:"):
		_, _ = cq.Answer(b, nil)
		pageStr := strings.TrimPrefix(data, "help:page:")
		page, err := strconv.Atoi(pageStr)
		if err != nil || page < 1 || page > 2 {
			page = 1
		}
		rm, refs, cleanup := keyboards.HelpRichMessage(h.Cfg, page)
		defer cleanup()
		if cq.Message == nil {
			if err := keyboards.EditInlineGuestRich(b, h.Cfg, cq.InlineMessageId, rm, keyboards.HelpPageMarkup(h.Cfg, page)); err != nil {
				h.Logger.Debug("edit inline help page failed", "error", err)
			}
			return ext.EndGroups
		}
		if err := h.editOrReplaceRich(b, cq.Message, rm, keyboards.HelpPageMarkup(h.Cfg, page), refs); err != nil {
			h.Logger.Debug("edit help page failed", "error", err)
		}
		return ext.EndGroups

	case strings.HasPrefix(data, "help:cat:"):
		parts := strings.Split(data, ":")
		if len(parts) < 4 {
			_, _ = cq.Answer(b, nil)
			return ext.EndGroups
		}
		catKey := parts[2]
		page, _ := strconv.Atoi(parts[3])
		if page < 1 || page > 2 {
			page = 1
		}
		cat, ok := keyboards.GetHelpCategory(catKey)
		if !ok {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Category not found."})
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, nil)
		rm := keyboards.HelpCategoryRichMessage(h.Cfg, cat, page)
		if cq.Message == nil {
			if err := keyboards.EditInlineGuestRich(b, h.Cfg, cq.InlineMessageId, rm, keyboards.HelpCategoryMarkupFor(h.Cfg, cat.Key, page)); err != nil {
				h.Logger.Debug("edit inline help category failed", "error", err)
			}
			return ext.EndGroups
		}
		if err := keyboards.EditRichAnimated(b, cq.Message, rm, keyboards.HelpCategoryMarkupFor(h.Cfg, cat.Key, page)); err != nil {
			h.Logger.Debug("edit help category failed", "error", err)
		}
		return ext.EndGroups
	}
	_, _ = cq.Answer(b, nil)
	return ext.EndGroups
}

func (h *Handler) editOrReplaceRich(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	refs []string,
) error {
	edited, err := keyboards.EditRichResult(b, msg, rm, markup, refs...)
	if err != nil {
		return err
	}
	if len(rm.Media) > 0 && edited != nil && len(keyboards.ExtractPhotoFileIDs(edited)) == 0 {
		chatID := msg.GetChat().Id
		if sent, sendErr := keyboards.SendRichAnimated(b, chatID, rm, refs, 0, &markup); sendErr == nil && sent != nil {
			keyboards.StopColorAnimation(chatID, msg.GetMessageId())
			_, _ = msg.Delete(b, nil)
			return nil
		}
	}
	target := edited
	if target == nil {
		target = &gotgbot.Message{
			MessageId: msg.GetMessageId(),
			Chat:      msg.GetChat(),
		}
	}
	keyboards.StartColorAnimation(b, target, rm, markup, refs...)
	return nil
}

func (h *Handler) handleCommandLink(ctx context.Context, b *gotgbot.Bot, extCtx *ext.Context, cq *gotgbot.CallbackQuery) error {
	if cq.Message == nil {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text:      "Add me to a group or open PM to use live bot commands!",
			ShowAlert: true,
		})
		return ext.EndGroups
	}
	chatID := cq.Message.GetChat().Id

	switch cq.Data {
	case "cmd:ping":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "ping") + " Refreshing..."})
		t0 := time.Now()
		mongoStatus := keyboards.IconText(h.Cfg, "ok") + " OK"
		dbStart := time.Now()
		if h.DB == nil {
			mongoStatus = keyboards.IconText(h.Cfg, "warn") + " Disabled"
		} else if err := h.DB.Ping(ctx); err != nil {
			mongoStatus = keyboards.IconText(h.Cfg, "error") + " Error"
		}
		dbLatency := time.Since(dbStart).Round(time.Millisecond)
		apiCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		apiOK, _ := h.Music.HealthCheck(apiCtx)
		cancel()
		vcReady := h.Voice != nil && h.Voice.Ready()
		rm, mk := keyboards.PingRichCardFor(
			h.Cfg,
			h.Cfg.BotName(),
			time.Since(t0).Round(time.Millisecond),
			mongoStatus,
			dbLatency,
			apiOK,
			vcReady,
			time.Since(h.StartTime).Round(time.Second),
			runtime.NumGoroutine(),
		)
		_ = keyboards.EditRichAnimated(b, cq.Message, rm, mk)

	case "cmd:stats":
		if h.DB == nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "MongoDB is disabled.", ShowAlert: true})
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "stats") + " Refreshing stats..."})
		st, err := h.DB.GetStats(ctx)
		if err != nil {
			errMK := keyboards.DefaultActionMarkupFor(h.Cfg)
			_, _ = keyboards.SendRichAnimated(b, chatID, keyboards.RichCardWithHTMLHeading(keyboards.FormatIconHeading(h.Cfg, "error", "Stats Error"), "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(err))+"</code></p></blockquote>", h.Cfg.BotName(), errMK), nil, 0, &errMK)
			return ext.EndGroups
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		activeCalls := 0
		if h.Voice != nil {
			activeCalls = len(h.Voice.ActiveCalls())
		}
		rm, mk := keyboards.StatsRichCardFor(h.Cfg, h.Cfg.BotName(), st.Users, st.Chats, st.TotalPlays, activeCalls, st.GBannedUsers, st.BlacklistedChats, float64(mem.Alloc)/(1024*1024))
		_ = keyboards.EditRichAnimated(b, cq.Message, rm, mk)

	case "cmd:queue:view":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "notes") + " Loading queue..."})
		cur, q, paused, loop, autoplay, speed, elapsed := h.Player.Snapshot(ctx, chatID)
		var curTrack *music.Track
		if cur != nil {
			curTrack = cur.Track
		}
		views := make([]keyboards.QueueItemView, 0, len(q))
		for _, item := range q {
			if item != nil && item.Track != nil {
				views = append(views, keyboards.QueueItemView{Title: item.Track.Title, DurationText: item.Track.DurationText})
			}
		}
		rm, mk := keyboards.QueueRichMessage(h.Cfg, curTrack, views, paused, loop, autoplay, speed, elapsed)
		_, _ = keyboards.SendRichAnimated(b, chatID, rm, nil, 0, &mk)

	case "cmd:queue:clear":
		if extCtx.EffectiveUser != nil {
			allowed, err := h.Guard.CanControlPlayback(ctx, b, chatID, extCtx.EffectiveUser.Id)
			if err != nil || !allowed {
				_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "shield") + " Admin or Auth User permission required!", ShowAlert: true})
				return ext.EndGroups
			}
		}
		n := h.Player.ClearQueue(ctx, chatID)
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: fmt.Sprintf("%s Cleared %d queued tracks", keyboards.IconText(h.Cfg, "broom"), n)})
		h.editQueueMessage(ctx, b, cq.Message, chatID)

	case "cmd:queue:shuffle":
		if extCtx.EffectiveUser != nil {
			allowed, err := h.Guard.CanControlPlayback(ctx, b, chatID, extCtx.EffectiveUser.Id)
			if err != nil || !allowed {
				_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "shield") + " Admin or Auth User permission required!", ShowAlert: true})
				return ext.EndGroups
			}
		}
		count, err := h.Player.Shuffle(ctx, chatID)
		if err != nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "error") + " " + keyboards.SanitizeUserError(err), ShowAlert: true})
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: fmt.Sprintf("%s Shuffled %d tracks", keyboards.IconText(h.Cfg, "shuffle"), count)})
		h.editQueueMessage(ctx, b, cq.Message, chatID)

	case "cmd:lyrics:now":
		cur, _, _, _, _, _, _ := h.Player.Snapshot(ctx, chatID)
		if cur == nil || cur.Track == nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Nothing is currently playing.", ShowAlert: true})
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "lyrics") + " Fetching lyrics..."})
		title := cur.Track.Title
		lCtx, cancel := context.WithTimeout(ctx, h.Cfg.HTTPTimeout)
		res, err := h.Music.Lyrics(lCtx, title, title, cur.Track.Artist)
		cancel()
		if err != nil {
			mk := keyboards.DefaultActionMarkupFor(h.Cfg)
			_, _ = keyboards.SendRichAnimated(b, chatID, keyboards.RichCardWithHTMLHeading(keyboards.FormatIconHeading(h.Cfg, "error", "Lyrics Unavailable"), "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(err))+"</code></p></blockquote>", h.Cfg.BotName(), mk), nil, 0, &mk)
			return ext.EndGroups
		}
		rm, mk := keyboards.LyricsRichCardFor(h.Cfg, h.Cfg.BotName(), res.Title, res.Artist, res.Lyrics)
		_, _ = keyboards.SendRichAnimated(b, chatID, rm, nil, 0, &mk)

	case "cmd:id":
		if extCtx.EffectiveUser == nil {
			_, _ = cq.Answer(b, nil)
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "id") + " Loading IDs..."})
		rm, mk := keyboards.IDRichCardFor(h.Cfg, h.Cfg.BotName(), extCtx.EffectiveUser.Id, chatID, 0)
		_, _ = keyboards.SendRichAnimated(b, chatID, rm, nil, 0, &mk)

	case "cmd:info":
		if extCtx.EffectiveUser == nil {
			_, _ = cq.Answer(b, nil)
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "user") + " Loading profile..."})
		u := extCtx.EffectiveUser
		role := "Member"
		if h.Guard.IsOwner(u.Id) {
			role = "Owner"
		} else if h.Guard.IsSudo(ctx, u.Id) {
			role = "Sudo"
		}
		rm, mk := keyboards.InfoRichCardFor(h.Cfg, h.Cfg.BotName(), u.Id, u.FirstName, u.Username, role)
		_, _ = keyboards.SendRichAnimated(b, chatID, rm, nil, 0, &mk)

	default:
		_, _ = cq.Answer(b, nil)
	}
	return ext.EndGroups
}

func (h *Handler) editQueueMessage(ctx context.Context, b *gotgbot.Bot, msg gotgbot.MaybeInaccessibleMessage, chatID int64) {
	cur, q, paused, loop, autoplay, speed, elapsed := h.Player.Snapshot(ctx, chatID)
	var curTrack *music.Track
	if cur != nil {
		curTrack = cur.Track
	}
	views := make([]keyboards.QueueItemView, 0, len(q))
	for _, item := range q {
		if item != nil && item.Track != nil {
			views = append(views, keyboards.QueueItemView{Title: item.Track.Title, DurationText: item.Track.DurationText})
		}
	}
	rm, mk := keyboards.QueueRichMessage(h.Cfg, curTrack, views, paused, loop, autoplay, speed, elapsed)
	_ = keyboards.EditRichAnimated(b, msg, rm, mk)
}

func (h *Handler) handlePlayer(ctx context.Context, b *gotgbot.Bot, extCtx *ext.Context, cq *gotgbot.CallbackQuery) error {
	if cq.Message == nil {
		_, _ = cq.Answer(b, nil)
		return ext.EndGroups
	}
	chatID := cq.Message.GetChat().Id
	action := strings.TrimPrefix(cq.Data, "player:")

	if strings.HasPrefix(action, "progress:") {
		cur, _, _, _, _, _, elapsed := h.Player.Snapshot(ctx, chatID)
		if cur == nil || cur.Track == nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Nothing is currently playing."})
			return ext.EndGroups
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
			Text: fmt.Sprintf("%s %s / %s — %s", keyboards.IconText(h.Cfg, "time"), music.FormatDuration(elapsed), cur.Track.DurationText, cur.Track.Title),
		})
		return ext.EndGroups
	}

	if extCtx.EffectiveUser != nil {
		allowed, err := h.Guard.CanControlPlayback(ctx, b, chatID, extCtx.EffectiveUser.Id)
		if err != nil || !allowed {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{
				Text:      keyboards.IconText(h.Cfg, "shield") + " Admin or Auth User permission required!",
				ShowAlert: true,
			})
			return ext.EndGroups
		}
	}

	switch action {
	case "pause":
		h.runPlayerActionWithFastAck(b, cq, keyboards.IconText(h.Cfg, "pause")+" Pausing...", func() (string, error) {
			if err := h.Player.Pause(ctx, chatID); err != nil {
				return "", err
			}
			return keyboards.IconText(h.Cfg, "pause") + " Paused", nil
		})

	case "resume":
		h.runPlayerActionWithFastAck(b, cq, keyboards.IconText(h.Cfg, "play")+" Resuming...", func() (string, error) {
			if err := h.Player.Resume(ctx, chatID); err != nil {
				return "", err
			}
			return keyboards.IconText(h.Cfg, "play") + " Resumed", nil
		})

	case "skip":
		h.runPlayerActionWithFastAck(b, cq, keyboards.IconText(h.Cfg, "skip")+" Skipping to next track...", func() (string, error) {
			next, err := h.Player.Skip(ctx, chatID)
			if err != nil {
				return "", err
			}
			if next == nil {
				return keyboards.IconText(h.Cfg, "skip") + " Queue finished", nil
			}
			return keyboards.IconText(h.Cfg, "skip") + " Skipped to " + next.Title, nil
		})

	case "stop":
		h.runPlayerActionWithFastAck(b, cq, keyboards.IconText(h.Cfg, "stop")+" Stopping playback...", func() (string, error) {
			if err := h.Player.Stop(ctx, chatID); err != nil {
				if voice.IsGroupCallEndedError(err) {
					_, _ = cq.Message.Delete(b, nil)
					return keyboards.IconText(h.Cfg, "muted") + " VC already ended — queue cleared", nil
				}
				return "", err
			}
			_, _ = cq.Message.Delete(b, nil)
			return keyboards.IconText(h.Cfg, "stop") + " Stopped & left VC", nil
		})

	case "autoplay":
		h.runPlayerActionWithFastAck(b, cq, keyboards.IconText(h.Cfg, "loop")+" Updating Autoplay...", func() (string, error) {
			enabled, err := h.Player.ToggleAutoplay(ctx, chatID, nil)
			if err != nil {
				return "", err
			}
			label := "OFF"
			if enabled {
				label = "ON"
			}
			return keyboards.IconText(h.Cfg, "loop") + " Autoplay: " + label, nil
		})

	case "close":
		keyboards.StopColorAnimation(chatID, cq.Message.GetMessageId())
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Closed"})
		_, _ = cq.Message.Delete(b, nil)

	default:
		_, _ = cq.Answer(b, nil)
	}
	return ext.EndGroups
}

// runPlayerActionWithFastAck executes fn asynchronously and answers cq within ~300ms
// so Telegram never leaves a spinning/expired button while a track is downloading or joining VC.
func (h *Handler) runPlayerActionWithFastAck(b *gotgbot.Bot, cq *gotgbot.CallbackQuery, pendingToast string, fn func() (string, error)) {
	type res struct {
		msg string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		msg, err := fn()
		ch <- res{msg: msg, err: err}
	}()

	select {
	case r := <-ch:
		if r.err != nil {
			if errors.Is(r.err, player.ErrTrackNotFound) {
				_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "notes") + " Track not found — try another track!", ShowAlert: true})
				return
			}
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "error") + " " + keyboards.SanitizeUserError(r.err), ShowAlert: true})
			return
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: r.msg})
	case <-time.After(300 * time.Millisecond):
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: pendingToast})
		r := <-ch
		if r.err != nil && cq.Message != nil {
			mk := keyboards.DefaultActionMarkupFor(h.Cfg)
			if errors.Is(r.err, player.ErrTrackNotFound) {
				rm := keyboards.RichQuoteWithButtons(keyboards.TrackNotFoundQuoteHTML(h.Cfg), mk)
				_, _ = keyboards.SendRichAnimated(b, cq.Message.GetChat().Id, rm, nil, 0, &mk)
				return
			}
			rm := keyboards.RichCardWithHTMLHeading(keyboards.FormatIconHeading(h.Cfg, "error", "Action Failed"), "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(r.err))+"</code></p></blockquote>", "", mk)
			_, _ = keyboards.SendRichAnimated(b, cq.Message.GetChat().Id, rm, nil, 0, &mk)
		}
	}
}

func (h *Handler) handleSongPick(ctx context.Context, b *gotgbot.Bot, extCtx *ext.Context, cq *gotgbot.CallbackQuery) error {
	vidID := strings.TrimPrefix(cq.Data, "song:pick:")
	if vidID == "" || cq.Message == nil {
		_, _ = cq.Answer(b, nil)
		return ext.EndGroups
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: keyboards.IconText(h.Cfg, "wait") + " Loading track..."})

	rCtx, cancel := context.WithTimeout(ctx, h.Cfg.HTTPTimeout)
	defer cancel()
	tr, err := h.Music.GetTrackDetails(rCtx, vidID)
	if err != nil || tr == nil {
		mk := keyboards.DefaultActionMarkupFor(h.Cfg)
		rm := keyboards.RichQuoteWithButtons(keyboards.TrackNotFoundQuoteHTML(h.Cfg), mk)
		_, _ = keyboards.SendRichAnimated(b, cq.Message.GetChat().Id, rm, nil, 0, &mk)
		return ext.EndGroups
	}

	chat := cq.Message.GetChat()
	if chat.Type == "private" {
		dlCtx, dlCancel := context.WithTimeout(ctx, h.Cfg.DownloadTimeout)
		defer dlCancel()
		path, _, dlErr := h.Music.DownloadTrack(dlCtx, tr, false)
		if dlErr != nil {
			mk := keyboards.DefaultActionMarkupFor(h.Cfg)
			rm := keyboards.RichQuoteWithButtons(keyboards.TrackNotFoundQuoteHTML(h.Cfg), mk)
			_, _ = keyboards.SendRichAnimated(b, chat.Id, rm, nil, 0, &mk)
			return ext.EndGroups
		}
		tr.LocalPath = path
		_, _ = cq.Message.Delete(b, nil)
		return h.sendPickedAudio(ctx, b, chat.Id, tr)
	}

	user := extCtx.EffectiveUser
	started, qPos, _, playErr := h.Player.EnqueueAndPlay(ctx, chat.Id, false, user.Id, user.FirstName, []music.Track{*tr}, false)
	if playErr != nil {
		mk := keyboards.DefaultActionMarkupFor(h.Cfg)
		if errors.Is(playErr, player.ErrMissingInvitePerm) {
			rm := keyboards.RichQuoteWithButtons(keyboards.EscapeHTML(playErr.Error()), mk)
			_, _ = keyboards.SendRichAnimated(b, chat.Id, rm, nil, 0, &mk)
			return ext.EndGroups
		}
		if errors.Is(playErr, player.ErrTrackNotFound) {
			rm := keyboards.RichQuoteWithButtons(keyboards.TrackNotFoundQuoteHTML(h.Cfg), mk)
			_, _ = keyboards.SendRichAnimated(b, chat.Id, rm, nil, 0, &mk)
			return ext.EndGroups
		}
		rm := keyboards.RichCardWithHTMLHeading(keyboards.FormatIconHeading(h.Cfg, "error", "Playback Failed"), "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(playErr))+"</code></p></blockquote>", h.Cfg.BotName(), mk)
		_, _ = keyboards.SendRichAnimated(b, chat.Id, rm, nil, 0, &mk)
		return ext.EndGroups
	}
	if !started {
		queueRM, queueMK := keyboards.QueueAddedRichMessage(h.Cfg, tr, qPos, 0, user.Id, user.FirstName)
		_, _ = keyboards.SendRich(b, chat.Id, queueRM, nil, 0, &queueMK)
	}
	return ext.EndGroups
}

func (h *Handler) sendPickedAudio(_ context.Context, b *gotgbot.Bot, chatID int64, tr *music.Track) error {
	if tr.LocalPath == "" {
		return nil
	}
	input, cleanup, err := keyboards.OpenMediaInput(tr.LocalPath)
	if err != nil {
		return err
	}
	defer cleanup()
	caption := fmt.Sprintf("%s <b>%s</b>", keyboards.IconHTML(h.Cfg, "music"), keyboards.EscapeHTML(tr.Title))
	_, err = b.SendAudio(chatID, input, &gotgbot.SendAudioOpts{
		Title:     tr.Title,
		Performer: tr.Artist,
		Duration:  int64(tr.DurationSec),
		Caption:   caption,
		ParseMode: "HTML",
	})
	if err != nil && keyboards.ShouldFallbackCustomEmoji(err, caption) && keyboards.ContainsCustomEmojiHTML(caption) {
		input2, cleanup2, openErr := keyboards.OpenMediaInput(tr.LocalPath)
		if openErr == nil {
			defer cleanup2()
			_, err = b.SendAudio(chatID, input2, &gotgbot.SendAudioOpts{
				Title:     tr.Title,
				Performer: tr.Artist,
				Duration:  int64(tr.DurationSec),
				Caption:   keyboards.StripCustomEmojiHTML(caption),
				ParseMode: "HTML",
			})
		}
	}
	return err
}
