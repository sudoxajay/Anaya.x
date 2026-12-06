package keyboards

import (
	"fmt"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

// HelpCommandDoc describes a single command row for Rich Message tables.
type HelpCommandDoc struct {
	Command     string
	Description string
}

// HelpCategory defines one module entry in the paginated help menu.
type HelpCategory struct {
	Key         string
	Label       string
	Page        int
	Title       string
	Summary     string
	Commands    []HelpCommandDoc
	Description string
}

var helpCategories = []HelpCategory{
	// Page 1
	{
		Key:     "admin",
		Label:   "Admin",
		Page:    1,
		Title:   "🛡 ADMIN COMMANDS",
		Summary: "Voice chat & group admin controls",
		Commands: []HelpCommandDoc{
			{"/pause", "Pause current voice chat stream"},
			{"/resume", "Resume paused stream"},
			{"/skip", "Skip to next queued track"},
			{"/stop | /end", "Stop stream & leave voice chat"},
			{"/playmode [everyone|admins]", "Restrict play command access"},
			{"/reload", "Refresh admin & auth cache"},
		},
	},
	{
		Key:     "auth",
		Label:   "Auth",
		Page:    1,
		Title:   "🔑 AUTH USERS",
		Summary: "Grant non-admins playback control rights",
		Commands: []HelpCommandDoc{
			{"/auth [reply|id]", "Authorize user in this group"},
			{"/unauth [reply|id]", "Revoke user authorization"},
			{"/authusers", "List authorized users"},
		},
	},
	{
		Key:     "gcast",
		Label:   "G-Cast",
		Page:    1,
		Title:   "📢 GLOBAL BROADCAST (SUDO)",
		Summary: "Broadcast announcements to tracked chats & users",
		Commands: []HelpCommandDoc{
			{"/gcast [-user] [-pin] [-btn ...]", "Broadcast replied msg/text with optional buttons"},
			{"/broadcast", "Alias for /gcast (auto-copies reply buttons)"},
		},
	},
	{
		Key:     "blchat",
		Label:   "BL-Chat",
		Page:    1,
		Title:   "🚫 BLACKLIST CHAT (SUDO)",
		Summary: "Block abusive chats from bot usage",
		Commands: []HelpCommandDoc{
			{"/blchat [chat_id] [reason]", "Blacklist current or target group"},
			{"/unblchat [chat_id]", "Remove chat from blacklist"},
			{"/blchats", "List blacklisted chats"},
		},
	},
	{
		Key:     "blusers",
		Label:   "BL-Users",
		Page:    1,
		Title:   "⛔ BLACKLIST USERS (SUDO)",
		Summary: "Block specific users locally",
		Commands: []HelpCommandDoc{
			{"/block [reply|id]", "Blacklist user"},
			{"/unblock [reply|id]", "Unblock user"},
			{"/blockedusers", "List blocked users"},
		},
	},
	{
		Key:     "cplay",
		Label:   "C-Play",
		Page:    1,
		Title:   "📡 CHANNEL PLAY",
		Summary: "Stream audio into a linked channel voice chat",
		Commands: []HelpCommandDoc{
			{"/channelplay <channel_id>", "Link target channel to group"},
			{"/channelplay disable", "Unlink channel"},
			{"/cplay <song/url>", "Play track inside linked channel VC"},
		},
	},
	{
		Key:     "gban",
		Label:   "G-Ban",
		Page:    1,
		Title:   "🔨 GLOBAL BAN (SUDO)",
		Summary: "Ban abusive users across all chats",
		Commands: []HelpCommandDoc{
			{"/gban [reply|id] [reason]", "Globally ban user"},
			{"/ungban [reply|id]", "Lift global ban"},
			{"/gbanned", "List globally banned users"},
		},
	},
	{
		Key:     "loop",
		Label:   "Loop",
		Page:    1,
		Title:   "🔁 LOOP & AUTOPLAY",
		Summary: "Repeat & continuous music discovery",
		Commands: []HelpCommandDoc{
			{"/loop [off|track|queue]", "Set repeat mode"},
			{"/autoplay [on|off]", "Auto-queue related songs when queue ends"},
		},
	},
	{
		Key:     "log",
		Label:   "Log",
		Page:    1,
		Title:   "📜 LOGGING",
		Summary: "Play log toggles & structured runtime logs",
		Commands: []HelpCommandDoc{
			{"/logger [on|off]", "Toggle play logging for this chat"},
			{"/logs", "Inspect recent structured JSON logs (Sudo)"},
		},
	},

	// Page 2
	{
		Key:     "ping",
		Label:   "Ping",
		Page:    2,
		Title:   "📡 PING & STATS",
		Summary: "Live health, latency & MongoDB metrics",
		Commands: []HelpCommandDoc{
			{"/ping", "Check Telegram, MongoDB, Music Engine & Voice health"},
			{"/stats", "View tracked users, groups, plays & Go heap"},
		},
	},
	{
		Key:     "play",
		Label:   "Play",
		Page:    2,
		Title:   "🎵 PLAY & QUEUE",
		Summary: "Stream music or video in Telegram Voice Chat",
		Commands: []HelpCommandDoc{
			{"/play <song/url>", "Stream HD audio in group VC (or download MP3 in PM)"},
			{"/playforce <song/url>", "Interrupt current track & play immediately"},
			{"/vplay <query/url>", "Stream audio + video in group VC"},
			{"/vplayforce <query/url>", "Interrupt & stream video immediately"},
			{"/queue", "View active track and upcoming queue"},
			{"/clearqueue", "Clear pending queue items"},
		},
	},
	{
		Key:     "shuffle",
		Label:   "Shuffle",
		Page:    2,
		Title:   "🔀 SHUFFLE",
		Summary: "Randomize upcoming songs",
		Commands: []HelpCommandDoc{
			{"/shuffle", "Randomly reorder queued tracks in this chat"},
		},
	},
	{
		Key:     "seek",
		Label:   "Seek",
		Page:    2,
		Title:   "⏩ SEEK",
		Summary: "Jump forward or rewind inside current stream",
		Commands: []HelpCommandDoc{
			{"/seek <seconds>", "Jump forward by N seconds"},
			{"/seekback <seconds>", "Rewind by N seconds"},
		},
	},
	{
		Key:     "song",
		Label:   "Song",
		Page:    2,
		Title:   "🎧 SONG DOWNLOADER & LYRICS",
		Summary: "Download MP3 audio or fetch synced lyrics",
		Commands: []HelpCommandDoc{
			{"/song <name/url>", "Download and upload MP3 audio"},
			{"/lyrics <song>", "Fetch synced & plain song lyrics"},
			{"PM Song Name", "Send any song name directly in DM to download"},
		},
	},
	{
		Key:     "speed",
		Label:   "Speed",
		Page:    2,
		Title:   "⚡ PLAYBACK SPEED",
		Summary: "Real-time pitch-preserving tempo control",
		Commands: []HelpCommandDoc{
			{"/speed <0.5 - 2.0>", "Change stream tempo (e.g. /speed 1.25)"},
		},
	},
	{
		Key:     "gpt",
		Label:   "AI-GPT",
		Page:    2,
		Title:   "🤖 AI ASSISTANT (GPT)",
		Summary: "Live-drafting AI chat assistant",
		Commands: []HelpCommandDoc{
			{"/gpt <prompt>", "Ask AI (streams live rich draft in DM)"},
			{"/ask <prompt>", "Alias for /gpt"},
		},
	},
	{
		Key:     "sticker",
		Label:   "Stick",
		Page:    2,
		Title:   "🧩 STICKER TOOLS",
		Summary: "Inspect sticker metadata",
		Commands: []HelpCommandDoc{
			{"/stickerid", "Reply to sticker for file_id, emoji & pack"},
			{"/getsticker", "Alias for /stickerid"},
		},
	},
	{
		Key:     "tagall",
		Label:   "TagAll",
		Page:    2,
		Title:   "📣 TAG ADMINS",
		Summary: "Mention group administrators cleanly",
		Commands: []HelpCommandDoc{
			{"/tagall [message]", "Mention group administrators in batches"},
			{"/cancel", "Cancel active tag-all job"},
		},
	},

	// Page 3
	{
		Key:     "info",
		Label:   "Info",
		Page:    3,
		Title:   "ℹ️ USER & CHAT INFO",
		Summary: "Inspect Telegram IDs & bot role",
		Commands: []HelpCommandDoc{
			{"/id", "Display your ID, chat ID & replied user ID"},
			{"/info", "Display user profile table"},
		},
	},
	{
		Key:     "group",
		Label:   "Group",
		Page:    3,
		Title:   "👥 GROUP TOOLS",
		Summary: "Group admin list & chat settings",
		Commands: []HelpCommandDoc{
			{"/admins", "List all group administrators"},
			{"/chatinfo", "Show group ID, members, loop & play mode"},
		},
	},
	{
		Key:     "extra",
		Label:   "Extra",
		Page:    3,
		Title:   "✨ EXTRA UTILITIES",
		Summary: "Multi-platform downloader & health check",
		Commands: []HelpCommandDoc{
			{"/extract <url>", "Extract Reels, TikTok, Spotify & SoundCloud"},
			{"/ping", "Check bot latency"},
		},
	},
	{
		Key:     "image",
		Label:   "Image",
		Page:    3,
		Title:   "🖼 TRACK ARTWORK",
		Summary: "HD track artwork & previews",
		Commands: []HelpCommandDoc{
			{"/thumb <song/url>", "Fetch track HD thumbnail & link"},
		},
	},
	{
		Key:     "action",
		Label:   "Action",
		Page:    3,
		Title:   "🎭 FUN ACTIONS",
		Summary: "Interactive group social actions",
		Commands: []HelpCommandDoc{
			{"/hug, /pat, /slap, /kiss", "Reply to a user for fun action cards"},
		},
	},
	{
		Key:     "search",
		Label:   "Search",
		Page:    3,
		Title:   "🔍 MUSIC SEARCH",
		Summary: "Interactive search picker",
		Commands: []HelpCommandDoc{
			{"/search <query>", "Search tracks & pick which one to play/download"},
			{"/yt <query>", "Alias for /search"},
		},
	},
	{
		Key:     "font",
		Label:   "Fonts",
		Page:    3,
		Title:   "🔤 FANCY FONT GENERATOR",
		Summary: "Transform text into Unicode fonts",
		Commands: []HelpCommandDoc{
			{"/font <text>", "Generate SmallCaps, Mono, Bold & Bubble fonts"},
		},
	},
	{
		Key:     "games",
		Label:   "Games",
		Page:    3,
		Title:   "🎮 TELEGRAM MINI GAMES",
		Summary: "Built-in Telegram animated games",
		Commands: []HelpCommandDoc{
			{"/dice, /dart, /bowling, /slot", "Send animated Telegram games"},
			{"/coin", "Flip a coin (Heads/Tails)"},
		},
	},
	{
		Key:     "hastag",
		Label:   "Hashtag",
		Page:    3,
		Title:   "#️⃣ HASHTAG GENERATOR",
		Summary: "Generate music & trending hashtags",
		Commands: []HelpCommandDoc{
			{"/hashtag <topic>", "Generate ready-to-copy hashtags"},
		},
	},
}

// GetHelpCategory returns a help category by key.
func GetHelpCategory(key string) (HelpCategory, bool) {
	for _, c := range helpCategories {
		if c.Key == key {
			return c, true
		}
	}
	return HelpCategory{}, false
}

// HelpRichMessage builds the clean photo-style Help menu with Banner photo,
// blockquote details, and proportional colored 3-column grid buttons inside the bubble.
func HelpRichMessage(cfg *config.Config, page int) (gotgbot.InputRichMessage, []string, func()) {
	if page < 1 || page > 3 {
		page = 1
	}

	mediaItem, usedRef, cleanup, ok := OpenRichPhotoResolved("help_banner", cfg.HelpImage, "")
	var medias []gotgbot.InputRichMessageMedia
	var refs []string
	imgTag := ""
	if ok {
		medias = append(medias, mediaItem)
		refs = append(refs, usedRef)
		imgTag = `<img src="tg://photo?id=help_banner"/>` + "\n"
	}

	richButtons := RichButtonsFromMarkup(HelpPageMarkup(cfg, page), "")
	htmlBody := fmt.Sprintf(
		"%s"+
			"<blockquote>\n"+
			"<p>🔗 ᴀsᴋ ʏᴏᴜʀ ᴅᴏᴜʙᴛs ᴀᴛ <a href=\"%s\">sᴜᴘᴘᴏʀᴛ ᴄʜᴀᴛ</a><br/>"+
			"✧ ʜᴇʟᴘ ᴅᴇᴛᴀɪʟs ✧<br/>"+
			"ᴄʜᴏᴏsᴇ ᴛʜᴇ ᴄᴀᴛᴇɢᴏʀʏ ғᴏʀ ᴡʜɪᴄʜ ʏᴏᴜ ᴡᴀɴɴᴀ ɢᴇᴛ ʜᴇʟᴘ. 👑 ᴠɪᴘ-sᴛʏʟᴇ sᴜᴘᴘᴏʀᴛ: ᴘʀɪᴏʀɪᴛʏ ʜᴇʟᴘ, ᴀɴʏᴛɪᴍᴇ. 🌐 ʟᴀɴɢᴜᴀɢᴇs: ᴀᴠᴀɪʟᴀʙʟᴇ ɪɴ 7 ʟᴀɴɢᴜᴀɢᴇs. ᴀʟʟ ᴄᴏᴍᴍᴀɴᴅs ᴄᴀɴ ʙᴇ ᴜsᴇᴅ ᴡɪᴛʜ: /</p>\n"+
			"</blockquote>\n"+
			"%s",
		imgTag,
		EscapeHTML(cfg.SupportURL),
		richButtons,
	)

	return gotgbot.InputRichMessage{
		Html:  htmlBody,
		Media: medias,
	}, refs, cleanup
}

// HelpCategoryRichMessage builds a structured Bot API 10.3 command table view for a help category
// with proportional colored quick-run and navigation buttons directly inside the bubble.
func HelpCategoryRichMessage(cfg *config.Config, cat HelpCategory, page int) gotgbot.InputRichMessage {
	rows := make([][]string, 0, len(cat.Commands))
	for _, cmd := range cat.Commands {
		rows = append(rows, []string{
			"<code>" + EscapeHTML(cmd.Command) + "</code>",
			EscapeHTML(cmd.Description),
		})
	}

	table := RichCompactTableHTML([]string{"Command", "Description"}, rows, cat.Summary)
	mk := HelpCategoryMarkup(cat.Key, page)
	return RichCardWithButtons(cat.Title, table, cfg.BotName()+" • All commands work with / or !", mk)
}

// HelpCaption renders legacy HTML fallback text for Help.
func HelpCaption(cfg *config.Config) string {
	return fmt.Sprintf(
		"🔗 ᴀsᴋ ʏᴏᴜʀ ᴅᴏᴜʙᴛs ᴀᴛ <a href=\"%s\">sᴜᴘᴘᴏʀᴛ ᴄʜᴀᴛ</a>\n"+
			"<blockquote>✧ ʜᴇʟᴘ ᴅᴇᴛᴀɪʟs ✧\n"+
			"ᴄʜᴏᴏsᴇ ᴛʜᴇ ᴄᴀᴛᴇɢᴏʀʏ ғᴏʀ ᴡʜɪᴄʜ ʏᴏᴜ ᴡᴀɴɴᴀ ɢᴇᴛ ʜᴇʟᴘ. 👑 ᴠɪᴘ-sᴛʏʟᴇ sᴜᴘᴘᴏʀᴛ: ᴘʀɪᴏʀɪᴛʏ ʜᴇʟᴘ, ᴀɴʏᴛɪᴍᴇ. 🌐 ʟᴀɴɢᴜᴀɢᴇs: ᴀᴠᴀɪʟᴀʙʟᴇ ɪɴ 7 ʟᴀɴɢᴜᴀɢᴇs. ᴀʟʟ ᴄᴏᴍᴍᴀɴᴅs ᴄᴀɴ ʙᴇ ᴜsᴇᴅ ᴡɪᴛʜ: /</blockquote>",
		EscapeHTML(cfg.SupportURL),
	)
}

// HelpPageMarkup builds the 3-page paginated colored grid matching the reference screenshot:
//
//	[ Support™ ] [ Updates™ ]         blue | green
//	[ 3x3 category grid ]             blue | green | red
//	[ < • ] [ • > ]                   blue | green
//	[ EXIT ]                          red, full width
func HelpPageMarkup(cfg *config.Config, page int) gotgbot.InlineKeyboardMarkup {
	if page < 1 {
		page = 3
	} else if page > 3 {
		page = 1
	}

	topRow := []gotgbot.InlineKeyboardButton{
		URLButton("Support™", cfg.SupportURL, StylePrimary),
		URLButton("Updates™", cfg.UpdatesURL, StyleSuccess),
	}
	styles := [3]string{StylePrimary, StyleSuccess, StyleDanger}

	var pageCats []HelpCategory
	for _, c := range helpCategories {
		if c.Page == page {
			pageCats = append(pageCats, c)
		}
	}

	rows := [][]gotgbot.InlineKeyboardButton{topRow}
	for i := 0; i < len(pageCats); i += 3 {
		row := make([]gotgbot.InlineKeyboardButton, 0, 3)
		for col := 0; col < 3 && i+col < len(pageCats); col++ {
			cat := pageCats[i+col]
			row = append(row, CallbackButton(cat.Label, fmt.Sprintf("help:cat:%s:%d", cat.Key, page), styles[col]))
		}
		rows = append(rows, row)
	}

	prevPage := page - 1
	if prevPage < 1 {
		prevPage = 3
	}
	nextPage := page + 1
	if nextPage > 3 {
		nextPage = 1
	}

	rows = append(rows,
		[]gotgbot.InlineKeyboardButton{
			CallbackButton("< •", fmt.Sprintf("help:page:%d", prevPage), StylePrimary),
			CallbackButton("• >", fmt.Sprintf("help:page:%d", nextPage), StyleSuccess),
		},
		[]gotgbot.InlineKeyboardButton{
			CallbackButton("Exit", "help:exit", StyleDanger),
		},
	)

	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// HelpCategoryMarkup builds clean quick-action and back-navigation buttons for an opened help category.
func HelpCategoryMarkup(catKey string, page int) gotgbot.InlineKeyboardMarkup {
	var rows [][]gotgbot.InlineKeyboardButton
	switch catKey {
	case "ping":
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			CallbackButton("Run Ping", "cmd:ping", StylePrimary),
			CallbackButton("Live Stats", "cmd:stats", StyleSuccess),
		})
	case "play", "admin":
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			CallbackButton("View Queue", "cmd:queue:view", StylePrimary),
			CallbackButton("Now Lyrics", "cmd:lyrics:now", StyleSuccess),
		})
	case "info":
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			CallbackButton("Show My ID", "cmd:id", StylePrimary),
			CallbackButton("My Profile", "cmd:info", StyleSuccess),
		})
	case "group":
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			CallbackButton("Group Admins", "cmd:admins", StylePrimary),
			CallbackButton("Chat Info", "cmd:chatinfo", StyleSuccess),
		})
	}
	rows = append(rows, []gotgbot.InlineKeyboardButton{
		CallbackButton("Back", fmt.Sprintf("help:page:%d", page), StylePrimary),
		CallbackButton("Home", "help:home", StyleSuccess),
		CallbackButton("Exit", "help:exit", StyleDanger),
	})
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}
