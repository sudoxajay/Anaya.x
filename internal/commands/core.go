package commands

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/keyboards"
)

// Start handles /start in private chats and groups using Telegram Rich Messages.
func (d *Deps) Start(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	user := ctx.EffectiveUser
	chat := ctx.EffectiveChat
	if msg == nil || user == nil || chat == nil {
		return nil
	}

	args := d.extractArgs(ctx)
	if chat.Type == "private" {
		if strings.EqualFold(args, "help") {
			d.notifyStartLogger(b, user, args)
			return d.Help(b, ctx)
		}
		if strings.HasPrefix(args, "song_") {
			songQuery := strings.TrimSpace(strings.TrimPrefix(args, "song_"))
			if songQuery != "" && d.Music != nil {
				d.notifyStartLogger(b, user, args)
				return d.downloadAndSendSong(bgCtx, b, msg, songQuery)
			}
		}
		draftID := time.Now().UnixNano()
		if draftID == 0 {
			draftID = 1
		}
		_, _ = b.SendRichMessageDraft(chat.Id, draftID, gotgbot.InputRichMessage{
			Html: fmt.Sprintf("<tg-thinking>Hey, Welcome to %s !</tg-thinking>", keyboards.EscapeHTML(d.Cfg.BotName())),
		}, nil)
		time.Sleep(650 * time.Millisecond)
		_, _ = b.SendRichMessageDraft(chat.Id, draftID, gotgbot.InputRichMessage{
			Html: "<tg-thinking>Listen to Free music in telegram VCs and in private</tg-thinking>",
		}, nil)
		time.Sleep(850 * time.Millisecond)
	}

	isPrivate := chat.Type == "private"
	rm, refs, cleanup := keyboards.StartRichMessageForChat(d.Cfg, user.Id, user.FirstName, isPrivate, chat.Id)
	defer cleanup()
	markup := keyboards.StartMarkupForChat(d.Cfg, isPrivate, chat.Id)

	if _, err := keyboards.SendRichAnimated(b, chat.Id, rm, refs, 0, &markup); err != nil {
		d.logWarn("failed sending rich start panel", "chat_id", chat.Id, "error", err)
		return err
	}

	if chat.Type == "private" {
		_, _ = keyboards.SendRich(b, chat.Id, keyboards.StartFollowupRichMessageFor(d.Cfg), nil, 0, nil)
		d.notifyStartLogger(b, user, args)
	}
	return ext.EndGroups
}

// Guest handles Telegram Guest Mode (Bot API 10.0) when someone mentions @bot in a chat
// where the bot is not a member, supporting start, help, lyrics, and song preview/download cards.
func (d *Deps) Guest(b *gotgbot.Bot, ctx *ext.Context) error {
	if ctx == nil || b == nil {
		return ext.EndGroups
	}
	msg := ctx.Update.GuestMessage
	if msg == nil {
		msg = ctx.EffectiveMessage
	}
	if msg == nil || msg.GuestQueryId == "" {
		return ext.EndGroups
	}

	caller := msg.From
	if caller == nil && msg.GuestBotCallerUser != nil {
		caller = msg.GuestBotCallerUser
	}
	// Avoid self-loops or non-admin automated bots while allowing anonymous group/channel admins.
	if caller != nil && (caller.Id == b.Id || (caller.IsBot && caller.Id != 1087968824 && caller.Id != 136817688)) {
		return ext.EndGroups
	}

	if d.Guard != nil && caller != nil {
		guardCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		allowed, reason := d.Guard.CheckAndTrack(guardCtx, ctx)
		cancel()
		if !allowed {
			_ = keyboards.AnswerGuestQuote(b, d.Cfg, msg.GuestQueryId, "Access Restricted", keyboards.IconHTML(d.Cfg, "ban")+" "+keyboards.EscapeHTML(reason))
			return ext.EndGroups
		}
	}

	var userID int64
	var firstName string
	if caller != nil {
		userID = caller.Id
		firstName = caller.FirstName
	}

	botUsername := ""
	if d.Cfg != nil {
		botUsername = d.Cfg.BotUsername()
	}
	if botUsername == "" {
		botUsername = b.Username
	}
	action, query := parseGuestInput(msg.GetText(), botUsername)

	var err error
	switch action {
	case "help":
		err = keyboards.AnswerGuestHelp(b, d.Cfg, msg.GuestQueryId, 1)
	case "lyrics":
		if query == "" {
			err = keyboards.AnswerGuestQuote(b, d.Cfg, msg.GuestQueryId, "Lyrics Usage", keyboards.IconHTML(d.Cfg, "lyrics")+" <b>Usage:</b> <code>@"+keyboards.EscapeHTML(botUsername)+" lyrics &lt;song name&gt;</code>")
		} else if d.Music == nil {
			err = keyboards.AnswerGuestQuote(b, d.Cfg, msg.GuestQueryId, "Lyrics Unavailable", keyboards.IconHTML(d.Cfg, "error")+" Music service is initializing. Please try again shortly.")
		} else {
			lCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			var title, artist string
			if parts := strings.SplitN(query, "-", 2); len(parts) == 2 {
				artist = strings.TrimSpace(parts[0])
				title = strings.TrimSpace(parts[1])
			}
			res, lErr := d.Music.Lyrics(lCtx, query, title, artist)
			cancel()
			if lErr != nil || res == nil {
				err = keyboards.AnswerGuestQuote(b, d.Cfg, msg.GuestQueryId, "Lyrics Unavailable", keyboards.IconHTML(d.Cfg, "error")+" Could not find lyrics for <code>"+keyboards.EscapeHTML(query)+"</code>.")
			} else {
				err = keyboards.AnswerGuestLyrics(b, d.Cfg, msg.GuestQueryId, res.Title, res.Artist, res.Lyrics)
			}
		}
	case "song":
		if query == "" || d.Music == nil {
			err = keyboards.AnswerGuestStart(b, d.Cfg, msg.GuestQueryId, userID, firstName)
		} else {
			sCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			tracks, rErr := d.Music.ResolveQuery(sCtx, query, false)
			cancel()
			if rErr != nil || len(tracks) == 0 {
				err = keyboards.AnswerGuestQuote(b, d.Cfg, msg.GuestQueryId, "Track Not Found", keyboards.TrackNotFoundQuoteHTML(d.Cfg))
			} else {
				err = keyboards.AnswerGuestSong(b, d.Cfg, msg.GuestQueryId, &tracks[0])
			}
		}
	default:
		err = keyboards.AnswerGuestStart(b, d.Cfg, msg.GuestQueryId, userID, firstName)
	}

	if err != nil {
		d.logWarn("answerGuestQuery failed", "guest_query_id", msg.GuestQueryId, "action", action, "error", err)
		return ext.EndGroups
	}
	if d.Logger != nil {
		d.Logger.Info("answered guest query", "user_id", userID, "action", action)
	}
	return ext.EndGroups
}

func parseGuestInput(rawText, botUsername string) (action, query string) {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return "start", ""
	}
	handle := "@" + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(botUsername), "@"))
	fields := strings.Fields(text)
	kept := make([]string, 0, len(fields))
	for i, f := range fields {
		clean := strings.TrimRight(f, ",.:;!?-")
		low := strings.ToLower(clean)
		if handle != "@" && low == handle {
			continue
		}
		if handle == "@" && i == 0 && strings.HasPrefix(low, "@") {
			continue
		}
		kept = append(kept, f)
	}
	rest := strings.TrimSpace(strings.TrimLeft(strings.Join(kept, " "), " ,.:;-"))
	if rest == "" {
		return "start", ""
	}

	parts := strings.Fields(rest)
	cmd := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(parts[0], "/"), "!"))
	if idx := strings.IndexByte(cmd, '@'); idx > 0 {
		cmd = cmd[:idx]
	}
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(strings.Join(parts[1:], " "))
	}

	switch cmd {
	case "start", "hi", "hello", "hey":
		if arg != "" && cmd == "start" {
			if strings.EqualFold(arg, "help") {
				return "help", ""
			}
			if strings.HasPrefix(arg, "song_") {
				return "song", strings.TrimSpace(strings.TrimPrefix(arg, "song_"))
			}
		}
		if arg != "" {
			return "song", arg
		}
		return "start", ""
	case "help", "commands":
		return "help", arg
	case "lyrics":
		return "lyrics", arg
	case "play", "song", "search", "yt":
		if arg == "" {
			return "help", ""
		}
		return "song", arg
	default:
		return "song", rest
	}
}

// Help handles /help and sends the paginated 3-page Rich Message help panel.
func (d *Deps) Help(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	if chat == nil {
		return nil
	}

	rm, refs, cleanup := keyboards.HelpRichMessage(d.Cfg, 1)
	defer cleanup()
	markup := keyboards.HelpPageMarkup(d.Cfg, 1)

	if _, err := keyboards.SendRichAnimated(b, chat.Id, rm, refs, 0, &markup); err != nil {
		d.Logger.Warn("failed sending rich help panel", "chat_id", chat.Id, "error", err)
		return err
	}
	return ext.EndGroups
}

// Ping checks Telegram API, MongoDB, ANAYA API, and runtime telemetry as a Rich Message Table.
func (d *Deps) Ping(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage

	t0 := time.Now()
	sent, err := d.replyRichQuote(b, msg, keyboards.IconHTML(d.Cfg, "ping")+" <i>Pinging services...</i>")
	if err != nil {
		return err
	}
	tgLatency := time.Since(t0).Round(time.Millisecond)

	mongoStatus := keyboards.IconText(d.Cfg, "ok") + " OK"
	dbStart := time.Now()
	if d.DB == nil {
		mongoStatus = keyboards.IconText(d.Cfg, "warn") + " Disabled"
	} else if err := d.DB.Ping(bgCtx); err != nil {
		mongoStatus = keyboards.IconText(d.Cfg, "error") + " Error"
	}
	dbLatency := time.Since(dbStart).Round(time.Millisecond)

	apiCtx, cancel := context.WithTimeout(bgCtx, 5*time.Second)
	defer cancel()
	apiOK, err := d.Music.HealthCheck(apiCtx)
	if err != nil {
		apiOK = false
	}

	rm, mk := keyboards.PingRichCardFor(
		d.Cfg,
		d.Cfg.BotName(),
		tgLatency,
		mongoStatus,
		dbLatency,
		apiOK,
		d.Voice.Ready(),
		time.Since(d.StartTime).Round(time.Second),
		runtime.NumGoroutine(),
	)
	_ = keyboards.EditRichAnimated(b, sent, rm, mk)
	return ext.EndGroups
}

// Stats shows database and active voice chat statistics as a Rich Message Table.
func (d *Deps) Stats(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	if d.DB == nil {
		_, _ = d.replyActionQuote(b, msg, keyboards.IconHTML(d.Cfg, "warn")+" MongoDB is not connected.")
		return ext.EndGroups
	}

	st, err := d.DB.GetStats(bgCtx)
	if err != nil {
		_, _ = d.replyRichCardIcon(b, msg, "error", "Stats Error", "<blockquote><p><code>"+keyboards.EscapeHTML(keyboards.SanitizeUserError(err))+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	ramMB := float64(mem.Alloc) / (1024 * 1024)

	rm, mk := keyboards.StatsRichCardFor(d.Cfg, d.Cfg.BotName(), st.Users, st.Chats, st.TotalPlays, len(d.Voice.ActiveCalls()), st.GBannedUsers, st.BlacklistedChats, ramMB)
	_, _ = d.replyRich(b, msg, rm, nil, &mk)
	return ext.EndGroups
}

// ID displays numeric user, chat, and replied user IDs in a Rich Table.
func (d *Deps) ID(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	user := ctx.EffectiveUser
	chat := ctx.EffectiveChat
	if msg == nil || user == nil || chat == nil {
		return nil
	}

	var repliedID int64
	if msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
		repliedID = msg.ReplyToMessage.From.Id
	}
	rm, mk := keyboards.IDRichCardFor(d.Cfg, d.Cfg.BotName(), user.Id, chat.Id, repliedID)
	_, _ = d.replyRich(b, msg, rm, nil, &mk)
	return ext.EndGroups
}

// Info displays user profile details in a Rich Message Table with bubble buttons.
func (d *Deps) Info(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	target := ctx.EffectiveUser
	if msg != nil && msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
		target = msg.ReplyToMessage.From
	}
	if target == nil {
		return nil
	}

	role := "Member"
	if d.Guard.IsOwner(target.Id) {
		role = "Owner"
	} else if d.Guard.IsSudo(bgCtx, target.Id) {
		role = "Sudo"
	}

	rm, mk := keyboards.InfoRichCardFor(d.Cfg, d.Cfg.BotName(), target.Id, target.FirstName, target.Username, role)
	_, _ = d.replyRich(b, msg, rm, nil, &mk)
	return ext.EndGroups
}

// LoggerToggle enables or disables play log flags for a chat (/logger on|off).
func (d *Deps) LoggerToggle(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	arg := strings.ToLower(d.extractArgs(ctx))
	if arg != "on" && arg != "off" {
		_, _ = d.replyActionQuote(b, msg, "Usage: <code>/logger on</code> or <code>/logger off</code>")
		return ext.EndGroups
	}
	enabled := arg == "on"
	if err := d.DB.SetChatLogging(bgCtx, ctx.EffectiveChat.Id, enabled); err != nil {
		_, _ = d.replyRichCardIcon(b, msg, "error", "Error", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	_, _ = d.replyActionQuote(b, msg, fmt.Sprintf("%s Chat play logging set to <b>%s</b>.", keyboards.IconHTML(d.Cfg, "logs"), strings.ToUpper(arg)))
	return ext.EndGroups
}

// Logs sends recent structured bot logs inside a collapsible Rich Message <details><pre> block.
func (d *Deps) Logs(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "ban")+" Sudo permission required.")
		return ext.EndGroups
	}
	logPath := d.Cfg.LogDir + "/anayamusic.log"
	data, err := os.ReadFile(logPath)
	if err != nil {
		_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "error", "Log Read Error", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 25 {
		lines = lines[len(lines)-25:]
	}
	out := strings.Join(lines, "\n")
	if len(out) > 6000 {
		out = out[len(out)-6000:]
	}
	body := fmt.Sprintf("<details open>\n<summary>Latest %d log lines</summary>\n<pre><code class=\"language-json\">%s</code></pre>\n</details>", len(lines), keyboards.EscapeHTML(out))
	_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "logs", "Recent Structured Logs", body, d.Cfg.BotName())
	return ext.EndGroups
}
