package commands

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/database"
	"anayamusic/internal/keyboards"
	"anayamusic/internal/music"
	"anayamusic/internal/player"
	"anayamusic/internal/voice"
)

// Play handles /play <query or url>.
func (d *Deps) Play(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, false, false, false)
}

// PlayForce handles /playforce <query or url>, interrupting current playback immediately without clearing the queue.
func (d *Deps) PlayForce(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, false, false, true)
}

// VPlay handles /vplay <query or url> (audio + video in VC).
func (d *Deps) VPlay(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, true, false, false)
}

// VPlayForce handles /vplayforce <query or url>, interrupting current playback to stream video immediately.
func (d *Deps) VPlayForce(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, true, false, true)
}

// CPlay handles /cplay <query or url> (plays in linked channel VC).
func (d *Deps) CPlay(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, false, true, false)
}

// CPlayForce handles /cplayforce <query or url>, interrupting linked channel VC playback immediately.
func (d *Deps) CPlayForce(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handlePlay(b, ctx, false, true, true)
}

func (d *Deps) handlePlay(b *gotgbot.Bot, ctx *ext.Context, isVideo, useChannel, forcePlay bool) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	chat := ctx.EffectiveChat
	user := ctx.EffectiveUser
	if msg == nil || chat == nil || user == nil {
		return nil
	}

	if chat.Type == "private" {
		return d.Song(b, ctx)
	}

	if forcePlay {
		if !d.requireControlPermission(bgCtx, b, ctx) {
			return ext.EndGroups
		}
	} else if d.DB != nil {
		if cs, err := d.DB.GetOrCreateChat(bgCtx, chat.Id, chat.Title, d.Cfg.AutoplayDefault); err == nil && cs.PlayMode == "admins" {
			if !d.requireControlPermission(bgCtx, b, ctx) {
				return ext.EndGroups
			}
		}
	}

	query := d.extractArgs(ctx)
	if query == "" && msg.ReplyToMessage != nil {
		query = strings.TrimSpace(msg.ReplyToMessage.Text)
	}
	if query == "" {
		cmdName := "/play"
		if forcePlay {
			cmdName = "/playforce"
		}
		_, _ = d.replyActionQuote(b, msg, "🎵 <b>Usage:</b> <code>"+cmdName+" &lt;song name or YouTube/Spotify/Reel link&gt;</code>")
		return ext.EndGroups
	}

	// Free the APIs from background Autoplay prefetching while this request resolves; if nothing
	// ends up queued or started, prefetch is resumed on return.
	playStart := time.Now()
	d.Player.SuspendPrefetch(bgCtx, chat.Id)
	queuedOrStarted := false
	defer func() {
		if !queuedOrStarted {
			d.Player.ResumePrefetch(context.Background(), chat.Id)
		}
	}()

	statusMsg, err := d.replyRichQuote(b, msg, "🔎 <i>Searching music...</i>")
	if err != nil {
		return err
	}

	resolveTimeout := d.Cfg.HTTPTimeout
	if resolveTimeout <= 0 || resolveTimeout > 25*time.Second {
		resolveTimeout = 25 * time.Second
	}
	resolveCtx, cancel := context.WithTimeout(bgCtx, resolveTimeout)
	defer cancel()

	tracks, err := d.Music.ResolveQuery(resolveCtx, query, isVideo)
	resolvedIn := time.Since(playStart)
	if err != nil || len(tracks) == 0 {
		if err != nil {
			d.Logger.Debug("track resolution failed", "query", query, "error", err)
		}
		_ = d.editTrackNotFoundQuote(b, statusMsg)
		return ext.EndGroups
	}

	enqueueList := tracks
	if len(tracks) > 1 && !strings.Contains(strings.ToLower(query), "list=") && !strings.Contains(strings.ToLower(query), "playlist") && !strings.Contains(strings.ToLower(query), "album/") {
		enqueueList = tracks[:1]
	}

	playTimeout := d.Cfg.DownloadTimeout + 35*time.Second
	if playTimeout < 45*time.Second {
		playTimeout = 45 * time.Second
	}
	playCtx, playCancel := context.WithTimeout(bgCtx, playTimeout)
	defer playCancel()

	var (
		started bool
		qPos    int
		first   *music.Track
		playErr error
	)
	if forcePlay {
		first, playErr = d.Player.ForcePlay(playCtx, chat.Id, useChannel, user.Id, user.FirstName, enqueueList, isVideo)
		started = playErr == nil
	} else {
		started, qPos, first, playErr = d.Player.EnqueueAndPlay(playCtx, chat.Id, useChannel, user.Id, user.FirstName, enqueueList, isVideo)
	}
	if playErr != nil {
		if errors.Is(playErr, player.ErrMissingInvitePerm) {
			mk := keyboards.DefaultActionMarkup()
			_ = keyboards.EditRich(b, statusMsg, keyboards.RichQuoteWithButtons(keyboards.EscapeHTML(playErr.Error()), mk), mk)
			return ext.EndGroups
		}
		if errors.Is(playErr, player.ErrTrackNotFound) {
			_ = d.editTrackNotFoundQuote(b, statusMsg)
			return ext.EndGroups
		}
		_ = d.editRichCard(b, statusMsg, "❌ Playback Error", "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(playErr))+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}

	queuedOrStarted = true
	if elapsed := time.Since(playStart); elapsed > 2*time.Second {
		d.Logger.Info("slow /play", "chat_id", chat.Id, "resolve_ms", resolvedIn.Milliseconds(), "total_ms", elapsed.Milliseconds(), "started", started)
	}
	if started {
		_, _ = statusMsg.Delete(b, nil)
		return ext.EndGroups
	}

	rows := [][]string{
		{"🎵 Track", keyboards.EscapeHTML(first.Title)},
		{"⏱ Duration", keyboards.EscapeHTML(first.DurationText)},
		{"🙋 Requested", keyboards.MentionHTML(user.Id, user.FirstName)},
	}
	if len(enqueueList) > 1 {
		rows = append(rows, []string{"📀 Playlist", fmt.Sprintf("+%d tracks queued", len(enqueueList)-1)})
	}
	table := keyboards.RichCompactTableHTML([]string{"Field", "Details"}, rows, "")
	queueMK := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				keyboards.CallbackButton("View Queue", "cmd:queue:view", keyboards.StylePrimary),
				keyboards.CallbackButton("Skip Now", "player:skip", keyboards.StyleSuccess),
			},
			{
				keyboards.CallbackButton("Commands", "help:page:2", keyboards.StylePrimary),
				keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger),
			},
		},
	}
	_ = d.editRichCard(b, statusMsg, fmt.Sprintf("➕ Added to Queue (#%d)", qPos), table, d.Cfg.BotName(), queueMK)
	return ext.EndGroups
}

// Pause pauses active VC playback.
func (d *Deps) Pause(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if err := d.Player.Pause(bgCtx, ctx.EffectiveChat.Id); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("⏸ <b>Stream paused</b> by %s.", keyboards.MentionHTML(ctx.EffectiveUser.Id, ctx.EffectiveUser.FirstName)))
	return ext.EndGroups
}

// Resume resumes paused VC playback.
func (d *Deps) Resume(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if err := d.Player.Resume(bgCtx, ctx.EffectiveChat.Id); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("▶ <b>Stream resumed</b> by %s.", keyboards.MentionHTML(ctx.EffectiveUser.Id, ctx.EffectiveUser.FirstName)))
	return ext.EndGroups
}

// Stop stops playback, clears queue, and leaves VC.
func (d *Deps) Stop(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	cur, q, _, _, _, _, _ := d.Player.Snapshot(bgCtx, ctx.EffectiveChat.Id)
	if cur == nil && len(q) == 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.VCInactiveHTML)
		return ext.EndGroups
	}
	if err := d.Player.Stop(bgCtx, ctx.EffectiveChat.Id); err != nil {
		if voice.IsGroupCallEndedError(err) {
			_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.VCAlreadyEndedHTML)
			return ext.EndGroups
		}
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(keyboards.SanitizeUserError(err)))
		return ext.EndGroups
	}
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("⏹ 𝐏𝐋𝐀𝐘𝐁𝐀𝐂𝐊 𝐒𝐓𝐎𝐏𝐏𝐄𝐃<br/><br/>Queue cleared &amp; disconnected from VC by %s. ✨", keyboards.MentionHTML(ctx.EffectiveUser.Id, ctx.EffectiveUser.FirstName)))
	return ext.EndGroups
}

// HandleVideoChatEnded cleans up playback, queue, and Autoplay searches when Telegram ends a VC.
func (d *Deps) HandleVideoChatEnded(_ *gotgbot.Bot, ctx *ext.Context) error {
	if ctx != nil && ctx.EffectiveChat != nil {
		d.Player.HandleCallEnded(context.Background(), ctx.EffectiveChat.Id)
	}
	return nil
}

// Skip skips to the next queued track (or next Autoplay track when enabled).
func (d *Deps) Skip(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.skipWith(b, ctx, d.Player.Skip)
}

// AutoplaySkip skips directly to the next Autoplay recommendation.
func (d *Deps) AutoplaySkip(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.skipWith(b, ctx, d.Player.AutoplaySkip)
}

func (d *Deps) skipWith(b *gotgbot.Bot, ctx *ext.Context, fn func(context.Context, int64) (*music.Track, error)) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	skipCtx, cancel := context.WithTimeout(bgCtx, 35*time.Second)
	defer cancel()
	next, err := fn(skipCtx, ctx.EffectiveChat.Id)
	if err != nil {
		if errors.Is(err, player.ErrTrackNotFound) {
			_, _ = d.replyTrackNotFoundQuote(b, ctx.EffectiveMessage)
			return ext.EndGroups
		}
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(keyboards.SanitizeUserError(err)))
		return ext.EndGroups
	}
	if next == nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "⏭ <b>Queue finished. Left Voice Chat.</b>")
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("⏭ <b>Skipped to:</b> %s", keyboards.EscapeHTML(next.Title)))
	return ext.EndGroups
}

// Queue displays the currently playing song and pending queue as a Rich Message Table.
func (d *Deps) Queue(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}

	cur, q, paused, loop, autoplay, speed, elapsed := d.Player.Snapshot(bgCtx, ctx.EffectiveChat.Id)
	var curTrack *music.Track
	if cur != nil {
		curTrack = cur.Track
	}
	views := make([]keyboards.QueueItemView, 0, len(q))
	for _, item := range q {
		if item != nil && item.Track != nil {
			views = append(views, keyboards.QueueItemView{
				Title:        item.Track.Title,
				DurationText: item.Track.DurationText,
			})
		}
	}
	rm, mk := keyboards.QueueRichMessage(d.Cfg, curTrack, views, paused, loop, autoplay, speed, elapsed)
	_, _ = d.replyRich(b, ctx.EffectiveMessage, rm, nil, &mk)
	return ext.EndGroups
}

// ClearQueue empties the upcoming queue while keeping the active song playing.
func (d *Deps) ClearQueue(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	n := d.Player.ClearQueue(bgCtx, ctx.EffectiveChat.Id)
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("🧹 Cleared <b>%d</b> queued tracks.", n))
	return ext.EndGroups
}

// Shuffle shuffles queued songs.
func (d *Deps) Shuffle(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	count, err := d.Player.Shuffle(bgCtx, ctx.EffectiveChat.Id)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("🔀 Shuffled <b>%d</b> queued tracks.", count))
	return ext.EndGroups
}

// Seek seeks forward by N seconds.
func (d *Deps) Seek(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handleSeek(b, ctx, 1)
}

// SeekBack rewinds by N seconds.
func (d *Deps) SeekBack(b *gotgbot.Bot, ctx *ext.Context) error {
	return d.handleSeek(b, ctx, -1)
}

func (d *Deps) handleSeek(b *gotgbot.Bot, ctx *ext.Context, sign int) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	arg := d.extractArgs(ctx)
	secs, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || secs <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: <code>/seek 20</code> or <code>/seekback 20</code>")
		return ext.EndGroups
	}
	if err := d.Player.Seek(bgCtx, ctx.EffectiveChat.Id, sign*secs); err != nil {
		_, _ = d.replyRichCard(b, ctx.EffectiveMessage, "❌ Seek Failed", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	dir := "forward"
	if sign < 0 {
		dir = "backward"
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("⏩ Seeked <b>%d seconds</b> %s.", secs, dir))
	return ext.EndGroups
}

// Loop sets loop mode (/loop off|track|queue).
func (d *Deps) Loop(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	arg := strings.ToLower(strings.TrimSpace(d.extractArgs(ctx)))
	var mode database.LoopMode
	switch arg {
	case "", "toggle":
		_, _, _, cur, _, _, _ := d.Player.Snapshot(bgCtx, ctx.EffectiveChat.Id)
		switch cur {
		case database.LoopOff:
			mode = database.LoopTrack
		case database.LoopTrack:
			mode = database.LoopQueue
		default:
			mode = database.LoopOff
		}
	case "off", "disable", "0":
		mode = database.LoopOff
	case "track", "single", "1", "one":
		mode = database.LoopTrack
	case "queue", "all", "enable":
		mode = database.LoopQueue
	default:
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: <code>/loop [off|track|queue]</code>")
		return ext.EndGroups
	}

	if err := d.Player.SetLoop(bgCtx, ctx.EffectiveChat.Id, mode); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("🔁 Loop mode set to <b>%s</b>.", strings.ToUpper(string(mode))))
	return ext.EndGroups
}

// Autoplay toggles continuous playback recommendations (/autoplay [on|off]).
func (d *Deps) Autoplay(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	arg := strings.ToLower(strings.TrimSpace(d.extractArgs(ctx)))
	var explicit *bool
	if arg == "on" || arg == "enable" {
		v := true
		explicit = &v
	} else if arg == "off" || arg == "disable" {
		v := false
		explicit = &v
	}

	enabled, err := d.Player.ToggleAutoplay(bgCtx, ctx.EffectiveChat.Id, explicit)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	state := "OFF"
	if enabled {
		state = "ON"
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("🔁 Autoplay is now <b>%s</b>.", state))
	return ext.EndGroups
}

// Speed changes playback tempo between 0.5x and 2.0x (/speed 1.25).
func (d *Deps) Speed(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	arg := strings.TrimSpace(d.extractArgs(ctx))
	val, err := strconv.ParseFloat(arg, 64)
	if err != nil || val < 0.5 || val > 2.0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: <code>/speed &lt;0.5 - 2.0&gt;</code> (e.g. <code>/speed 1.25</code>)")
		return ext.EndGroups
	}
	if err := d.Player.SetSpeed(bgCtx, ctx.EffectiveChat.Id, val); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyPlaybackQuote(b, ctx.EffectiveMessage, fmt.Sprintf("⚡ Playback speed set to <b>%.2fx</b>.", val))
	return ext.EndGroups
}

// Song downloads and uploads MP3 audio directly to the chat (/song <query or link>).
func (d *Deps) Song(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	query := d.extractArgs(ctx)
	if query == "" && ctx.EffectiveMessage != nil && ctx.EffectiveMessage.ReplyToMessage != nil {
		query = strings.TrimSpace(ctx.EffectiveMessage.ReplyToMessage.Text)
	}
	if query == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🎧 <b>Usage:</b> <code>/song &lt;song name or link&gt;</code>")
		return ext.EndGroups
	}
	return d.downloadAndSendSong(bgCtx, b, ctx.EffectiveMessage, query)
}

// DirectSongMessage handles plain song-name messages in private chat (matching Screenshot 1/2).
func (d *Deps) DirectSongMessage(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	if msg == nil || strings.TrimSpace(msg.Text) == "" {
		return nil
	}
	return d.downloadAndSendSong(bgCtx, b, msg, strings.TrimSpace(msg.Text))
}

func (d *Deps) downloadAndSendSong(ctx context.Context, b *gotgbot.Bot, msg *gotgbot.Message, query string) error {
	status, err := d.replyRichQuote(b, msg, "🔎 <i>Searching &amp; downloading audio...</i>")
	if err != nil {
		return err
	}

	resolveCtx, cancel := context.WithTimeout(ctx, d.Cfg.HTTPTimeout*2)
	defer cancel()
	tracks, err := d.Music.ResolveQuery(resolveCtx, query, false)
	if err != nil || len(tracks) == 0 {
		if err != nil {
			d.Logger.Debug("song resolve failed", "query", query, "error", err)
		}
		_ = d.editTrackNotFoundQuote(b, status)
		return ext.EndGroups
	}

	if err := d.SendTrackAudio(ctx, b, msg.Chat.Id, msg.MessageId, &tracks[0]); err != nil {
		if errors.Is(err, player.ErrTrackNotFound) {
			_ = d.editTrackNotFoundQuote(b, status)
			return ext.EndGroups
		}
		_ = d.editRichCard(b, status, "❌ Download Failed", "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(err))+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	_, _ = status.Delete(b, nil)
	return ext.EndGroups
}

// Lyrics fetches synced or plain lyrics (/lyrics <song>) as a Rich Message.
func (d *Deps) Lyrics(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	query := d.extractArgs(ctx)
	if query == "" {
		if cur, _, _, _, _, _, _ := d.Player.Snapshot(bgCtx, ctx.EffectiveChat.Id); cur != nil && cur.Track != nil {
			query = cur.Track.Title
		}
	}
	if query == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "📝 <b>Usage:</b> <code>/lyrics &lt;song name&gt;</code>")
		return ext.EndGroups
	}

	lCtx, cancel := context.WithTimeout(bgCtx, d.Cfg.HTTPTimeout)
	defer cancel()

	var title, artist string
	if parts := strings.SplitN(query, "-", 2); len(parts) == 2 {
		artist = strings.TrimSpace(parts[0])
		title = strings.TrimSpace(parts[1])
	}
	res, err := d.Music.Lyrics(lCtx, query, title, artist)
	if err != nil {
		_, _ = d.replyRichCard(b, ctx.EffectiveMessage, "❌ Lyrics Unavailable", "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(err))+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}

	rm, mk := keyboards.LyricsRichCard(d.Cfg.BotName(), res.Title, res.Artist, res.Lyrics)
	_, _ = d.replyRich(b, ctx.EffectiveMessage, rm, nil, &mk)
	return ext.EndGroups
}

// Search searches tracks and displays a Rich Table + proportional inside-bubble picker buttons (/search <query>).
func (d *Deps) Search(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	query := d.extractArgs(ctx)
	if query == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🔍 <b>Usage:</b> <code>/search &lt;song name&gt;</code>")
		return ext.EndGroups
	}

	sCtx, cancel := context.WithTimeout(bgCtx, d.Cfg.HTTPTimeout)
	defer cancel()

	tracks, err := d.Music.Search(sCtx, query, 5)
	if err != nil || len(tracks) == 0 {
		if err != nil {
			d.Logger.Debug("search failed", "query", query, "error", err)
		}
		_, _ = d.replyTrackNotFoundQuote(b, ctx.EffectiveMessage)
		return ext.EndGroups
	}

	rm, mk := keyboards.SearchRichMessage(d.Cfg, query, tracks)
	_, _ = d.replyRich(b, ctx.EffectiveMessage, rm, nil, &mk)
	return ext.EndGroups
}

// Thumb fetches cover artwork and metadata for a song/link (/thumb <query>) with bubble buttons.
func (d *Deps) Thumb(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	query := d.extractArgs(ctx)
	if query == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🖼 <b>Usage:</b> <code>/thumb &lt;song or YouTube link&gt;</code>")
		return ext.EndGroups
	}

	rCtx, cancel := context.WithTimeout(bgCtx, d.Cfg.HTTPTimeout)
	defer cancel()
	tracks, err := d.Music.ResolveQuery(rCtx, query, false)
	if err != nil || len(tracks) == 0 {
		_, _ = d.replyTrackNotFoundQuote(b, ctx.EffectiveMessage)
		return ext.EndGroups
	}
	tr := tracks[0]
	thumb := tr.Thumbnail

	mediaItem, usedRef, cleanup, ok := keyboards.OpenRichPhotoResolved("art", thumb, "")
	defer cleanup()

	var medias []gotgbot.InputRichMessageMedia
	var refs []string
	imgTag := ""
	if ok {
		medias = append(medias, mediaItem)
		refs = append(refs, usedRef)
		imgTag = "<img src=\"tg://photo?id=art\"/>\n"
	}

	var row1 []gotgbot.InlineKeyboardButton
	if tr.ID != "" {
		row1 = append(row1, keyboards.CallbackButton("Play Track", "song:pick:"+tr.ID, keyboards.StyleSuccess))
	}
	if tr.URL != "" {
		row1 = append(row1, keyboards.URLButton("Open Link", tr.URL, keyboards.StylePrimary))
	}
	var row2 []gotgbot.InlineKeyboardButton
	if tr.URL != "" {
		row2 = append(row2, keyboards.CopyButton("Copy Link", tr.URL, keyboards.StylePrimary))
	}
	row2 = append(row2, keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger))

	var kbRows [][]gotgbot.InlineKeyboardButton
	if len(row1) > 0 {
		kbRows = append(kbRows, row1)
	}
	kbRows = append(kbRows, row2)
	mk := gotgbot.InlineKeyboardMarkup{InlineKeyboard: kbRows}

	htmlBody := fmt.Sprintf(
		"<h3>🖼 %s</h3>\n<blockquote>\n%s<p>⏱ <b>Duration:</b> %s</p>\n</blockquote>\n<footer>%s</footer>\n%s",
		keyboards.EscapeHTML(tr.Title),
		imgTag,
		keyboards.EscapeHTML(tr.DurationText),
		keyboards.EscapeHTML(d.Cfg.BotName()),
		keyboards.RichButtonsFromMarkup(mk, ""),
	)
	_, _ = d.replyRich(b, ctx.EffectiveMessage, gotgbot.InputRichMessage{Html: htmlBody, Media: medias}, refs, &mk)
	return ext.EndGroups
}

// Extract extracts media URLs from external platforms (/extract <url>).
func (d *Deps) Extract(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	target := strings.TrimSpace(d.extractArgs(ctx))
	if target == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🔗 <b>Usage:</b> <code>/extract &lt;Instagram/TikTok/Spotify/SoundCloud URL&gt;</code>")
		return ext.EndGroups
	}

	eCtx, cancel := context.WithTimeout(bgCtx, d.Cfg.HTTPTimeout)
	defer cancel()
	tracks, err := d.Music.ResolveQuery(eCtx, target, false)
	if err != nil || len(tracks) == 0 {
		errTxt := "extraction failed"
		if err != nil {
			errTxt = keyboards.SanitizeUserError(err)
		}
		_, _ = d.replyRichCard(b, ctx.EffectiveMessage, "❌ Extraction Failed", "<blockquote><p><code>"+keyboards.EscapeHTML(errTxt)+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	tr := tracks[0]

	table := keyboards.RichCompactTableHTML(
		[]string{"Field", "Value"},
		[][]string{
			{"🌐 Platform", "<code>" + keyboards.EscapeHTML(strings.ToUpper(tr.Platform)) + "</code>"},
			{"🎵 Title", keyboards.EscapeHTML(tr.Title)},
			{"⏱ Duration", "<code>" + keyboards.EscapeHTML(tr.DurationText) + "</code>"},
		},
		"",
	)
	var rows [][]gotgbot.InlineKeyboardButton
	if tr.DirectURL != "" {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			keyboards.URLButton("Download Stream", tr.DirectURL, keyboards.StyleSuccess),
		})
	}
	navRow := []gotgbot.InlineKeyboardButton{
		keyboards.CallbackButton("Commands", "help:page:3", keyboards.StylePrimary),
		keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger),
	}
	if tr.URL != "" {
		navRow = append([]gotgbot.InlineKeyboardButton{keyboards.CopyButton("Copy URL", tr.URL, keyboards.StylePrimary)}, navRow...)
	}
	rows = append(rows, navRow)
	mk := gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
	_, _ = d.replyRichCardMarkup(b, ctx.EffectiveMessage, "✨ Media Extracted", table, d.Cfg.BotName(), mk)
	return ext.EndGroups
}
