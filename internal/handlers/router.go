package handlers

import (
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"

	"anayamusic/internal/callbacks"
	"anayamusic/internal/commands"
	"anayamusic/internal/keyboards"
)

// Register attaches all command, callback, and message handlers to the dispatcher.
func Register(d *ext.Dispatcher, cmd *commands.Deps, cb *callbacks.Handler) {
	prefixes := []rune("/!")

	addCmd := func(name string, fn handlers.Response) {
		c := handlers.NewCommand(name, fn).SetTriggers(prefixes)
		d.AddHandler(c)
	}

	// Core
	addCmd("start", cmd.Start)
	addCmd("help", cmd.Help)
	addCmd("ping", cmd.Ping)
	addCmd("stats", cmd.Stats)
	addCmd("id", cmd.ID)
	addCmd("info", cmd.Info)
	addCmd("logger", cmd.LoggerToggle)
	addCmd("logs", cmd.Logs)

	// Music & Voice Chat
	addCmd("play", cmd.Play)
	addCmd("p", cmd.Play)
	addCmd("playforce", cmd.PlayForce)
	addCmd("pf", cmd.PlayForce)
	addCmd("vplay", cmd.VPlay)
	addCmd("vplayforce", cmd.VPlayForce)
	addCmd("cplay", cmd.CPlay)
	addCmd("cplayforce", cmd.CPlayForce)
	addCmd("pause", cmd.Pause)
	addCmd("resume", cmd.Resume)
	addCmd("stop", cmd.Stop)
	addCmd("end", cmd.Stop)
	addCmd("skip", cmd.Skip)
	addCmd("next", cmd.Skip)
	addCmd("askip", cmd.AutoplaySkip)
	addCmd("queue", cmd.Queue)
	addCmd("q", cmd.Queue)
	addCmd("clearqueue", cmd.ClearQueue)
	addCmd("shuffle", cmd.Shuffle)
	addCmd("seek", cmd.Seek)
	addCmd("seekback", cmd.SeekBack)
	addCmd("loop", cmd.Loop)
	addCmd("autoplay", cmd.Autoplay)
	addCmd("speed", cmd.Speed)
	addCmd("song", cmd.Song)
	addCmd("lyrics", cmd.Lyrics)
	addCmd("search", cmd.Search)
	addCmd("yt", cmd.Search)
	addCmd("thumb", cmd.Thumb)
	addCmd("extract", cmd.Extract)

	// Auth, Admin & Moderation
	addCmd("auth", cmd.Auth)
	addCmd("unauth", cmd.UnAuth)
	addCmd("authusers", cmd.AuthUsers)
	addCmd("playmode", cmd.PlayMode)
	addCmd("reload", cmd.Reload)
	addCmd("channelplay", cmd.ChannelPlay)
	addCmd("gcast", cmd.GCast)
	addCmd("broadcast", cmd.GCast)
	addCmd("blchat", cmd.BLChat)
	addCmd("unblchat", cmd.UnBLChat)
	addCmd("blchats", cmd.BLChats)
	addCmd("block", cmd.BlockUser)
	addCmd("unblock", cmd.UnblockUser)
	addCmd("blockedusers", cmd.BlockedUsers)
	addCmd("gban", cmd.GBan)
	addCmd("ungban", cmd.UnGBan)
	addCmd("gbanned", cmd.GBanned)
	addCmd("addsudo", cmd.AddSudo)
	addCmd("delsudo", cmd.DelSudo)
	addCmd("admins", cmd.Admins)
	addCmd("chatinfo", cmd.ChatInfo)

	// Extras & Games
	addCmd("gpt", cmd.GPT)
	addCmd("ask", cmd.GPT)
	addCmd("stickerid", cmd.StickerID)
	addCmd("getsticker", cmd.StickerID)
	addCmd("tagall", cmd.TagAll)
	addCmd("all", cmd.TagAll)
	addCmd("cancel", cmd.CancelTagAll)
	addCmd("font", cmd.Font)
	addCmd("hashtag", cmd.Hashtag)
	addCmd("dice", cmd.Dice("🎲"))
	addCmd("dart", cmd.Dice("🎯"))
	addCmd("bowling", cmd.Dice("🎳"))
	addCmd("slot", cmd.Dice("🎰"))
	addCmd("coin", cmd.Coin)
	addCmd("hug", cmd.Action("hugs", "🫂"))
	addCmd("pat", cmd.Action("pats", "🫶"))
	addCmd("slap", cmd.Action("slaps", "👋"))
	addCmd("kiss", cmd.Action("kisses", "😘"))

	// Inline button callbacks
	d.AddHandler(handlers.NewCallback(func(_ *gotgbot.CallbackQuery) bool {
		return true
	}, cb.Handle))

	// Telegram Guest Mode (Bot API 10.0): answer @bot mentions in chats where the bot is not a member.
	// AllowBot lets anonymous group admins (@GroupAnonymousBot) invoke Guest Mode as well.
	d.AddHandler(handlers.NewMessage(func(msg *gotgbot.Message) bool {
		return msg.GuestQueryId != ""
	}, cmd.Guest).SetAllowGuestMessage(true).SetAllowBot(true))

	// Log bot added/removed events in groups and stop active VC playback if removed.
	d.AddHandler(handlers.NewMyChatMember(nil, cmd.HandleMyChatMember))

	// Clear playback, queue, and Autoplay tasks immediately if a group Video Chat ends or bot is removed.
	d.AddHandler(handlers.NewMessage(func(msg *gotgbot.Message) bool {
		return msg.VideoChatEnded != nil || (msg.LeftChatMember != nil && msg.LeftChatMember.Id == cmd.Cfg.BotID())
	}, cmd.HandleVideoChatEnded))

	// Welcome message when bot is added to a group
	d.AddHandler(handlers.NewMessage(func(msg *gotgbot.Message) bool {
		return len(msg.NewChatMembers) > 0
	}, func(b *gotgbot.Bot, ctx *ext.Context) error {
		msg := ctx.EffectiveMessage
		if msg == nil {
			return nil
		}
		for _, member := range msg.NewChatMembers {
			if member.Id == cmd.Cfg.BotID() {
				rm, refs, cleanup := keyboards.StartRichMessageForChat(cmd.Cfg, 0, msg.Chat.Title, false, msg.Chat.Id)
				markup := keyboards.StartMarkupForChat(cmd.Cfg, false, msg.Chat.Id)
				_, _ = keyboards.SendRichAnimated(b, msg.Chat.Id, rm, refs, 0, &markup)
				cleanup()
				break
			}
		}
		return nil
	}))

	// Direct song name in private chat (matching Screenshot 1/2 prompt)
	d.AddHandler(handlers.NewMessage(func(msg *gotgbot.Message) bool {
		if msg.Chat.Type != "private" {
			return false
		}
		t := strings.TrimSpace(msg.Text)
		return t != "" && !strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "!")
	}, cmd.DirectSongMessage))
}
