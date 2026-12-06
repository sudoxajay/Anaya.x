package keyboards

import (
	"fmt"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

// StartRichMessage builds the clean unquoted ANAYA MUSIC Welcome panel using
// Telegram Bot API 10.3 Rich Messages with proportional colored buttons inside the bubble.
func StartRichMessage(cfg *config.Config, userID int64, userFirstName string) (gotgbot.InputRichMessage, []string, func()) {
	return StartRichMessageForChat(cfg, userID, userFirstName, true, 0)
}

// StartRichMessageForChat builds the Welcome Rich Message banner and button layout.
func StartRichMessageForChat(cfg *config.Config, userID int64, userFirstName string, isPrivate bool, chatID int64) (gotgbot.InputRichMessage, []string, func()) {
	mediaItem, usedRef, cleanup, ok := OpenRichPhotoResolved("banner", cfg.StartMedia, "")
	var medias []gotgbot.InputRichMessageMedia
	var refs []string
	imgTag := ""
	if ok {
		medias = append(medias, mediaItem)
		refs = append(refs, usedRef)
		imgTag = `<img src="tg://photo?id=banner"/>` + "\n"
	}

	return gotgbot.InputRichMessage{
		Html:  buildStartRichHTML(cfg, userID, userFirstName, imgTag, StartMarkupForChat(cfg, isPrivate, chatID)),
		Media: medias,
	}, refs, cleanup
}

func startBrandLabel(botName string) string {
	brand := strings.TrimSpace(strings.ToUpper(botName))
	if trimmed := strings.TrimSpace(strings.TrimSuffix(brand, "MUSIC")); trimmed != "" {
		return trimmed
	}
	return brand
}

func buildStartRichHTML(cfg *config.Config, userID int64, userFirstName, imgTag string, markup gotgbot.InlineKeyboardMarkup) string {
	mention := MentionHTML(userID, userFirstName)
	if strings.TrimSpace(userFirstName) == "" {
		mention = MentionHTML(userID, "Listener")
	}

	richButtons := RichButtonsFromMarkup(markup, "")
	botName := cfg.BotName()
	brand := startBrandLabel(botName)

	var card strings.Builder
	fmt.Fprintf(&card, "<p><code>%s  •  MUSIC</code></p>\n", EscapeHTML(brand))
	card.WriteString("<p>⚡ <code>A NEW SOUND EXPERIENCE</code></p>\n")
	card.WriteString("<p><code>BORN TO PLAY MUSIC</code></p>\n")

	sign := ""
	if n := strings.TrimSpace(cfg.OwnerName); n != "" {
		sign = fmt.Sprintf("<p><code>- %s</code></p>\n", EscapeHTML(n))
	}

	return fmt.Sprintf(
		"%s"+
			"<h2>Welcome To <a href=\"%s\">%s</a>!!</h2>\n"+
			"<blockquote>\n%s</blockquote>\n"+
			"<aside>❝ 🎧 ʜᴇʏ, %s ❞</aside>\n"+
			"<blockquote><p>Enjoy Premium and unlimited Listening experience with %s Bot ✦</p>\n%s</blockquote>\n"+
			"%s",
		imgTag,
		EscapeHTML(cfg.AddGroupURL()),
		EscapeHTML(botName),
		card.String(),
		mention,
		EscapeHTML(botName),
		sign,
		richButtons,
	)
}

// StartCaption renders legacy fallback HTML for environments without rich message rendering.
func StartCaption(cfg *config.Config, userID int64, userFirstName string) string {
	mention := MentionHTML(userID, userFirstName)
	if strings.TrimSpace(userFirstName) == "" {
		mention = MentionHTML(userID, "Listener")
	}

	return fmt.Sprintf(
		"<b>Welcome To %s!!</b>\n\n"+
			"❝ 🎧 ʜᴇʏ, %s ❞\n\n"+
			"Enjoy Premium and unlimited Listening experience with %s Bot ✦",
		EscapeHTML(cfg.BotName()),
		mention,
		EscapeHTML(cfg.BotName()),
	)
}

// StartGuestCaption renders the full /start panel text in standard Telegram HTML
// for Guest Mode photo/text fallbacks when RichMessage cannot be sent directly.
func StartGuestCaption(cfg *config.Config, userID int64, userFirstName string) string {
	mention := MentionHTML(userID, userFirstName)
	if strings.TrimSpace(userFirstName) == "" {
		mention = MentionHTML(userID, "Listener")
	}

	botName := cfg.BotName()
	brand := startBrandLabel(botName)
	sign := ""
	if n := strings.TrimSpace(cfg.OwnerName); n != "" {
		sign = fmt.Sprintf("\n<code>- %s</code>", EscapeHTML(n))
	}

	return fmt.Sprintf(
		"<b>Welcome To <a href=\"%s\">%s</a>!!</b>\n\n"+
			"<blockquote><code>%s  •  MUSIC</code>\n"+
			"⚡ <code>A NEW SOUND EXPERIENCE</code>\n"+
			"<code>BORN TO PLAY MUSIC</code></blockquote>\n\n"+
			"❝ 🎧 ʜᴇʏ, %s ❞\n\n"+
			"<blockquote>Enjoy Premium and unlimited Listening experience with %s Bot ✦%s</blockquote>",
		EscapeHTML(cfg.AddGroupURL()),
		EscapeHTML(botName),
		EscapeHTML(brand),
		mention,
		EscapeHTML(botName),
		sign,
	)
}

// GuestStartMarkup mirrors StartMarkup for Guest Mode using inline/group-safe buttons
// (never WebApp buttons) and converting "Help & Commands" into a deep link (?start=help)
// when the bot username is known so users in non-member chats can open help cleanly.
func GuestStartMarkup(cfg *config.Config) gotgbot.InlineKeyboardMarkup {
	base := StartMarkupForChat(cfg, false, 0)
	if cfg != nil && cfg.BotUsername() != "" {
		rows := make([][]gotgbot.InlineKeyboardButton, len(base.InlineKeyboard))
		for i, row := range base.InlineKeyboard {
			newRow := make([]gotgbot.InlineKeyboardButton, len(row))
			copy(newRow, row)
			for j, btn := range newRow {
				if btn.CallbackData == "help:page:1" {
					newRow[j] = URLButton(btn.Text, cfg.HelpDeepLinkURL(), btn.Style)
				}
			}
			rows[i] = newRow
		}
		base = gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
	}
	return SanitizeGuestMarkup(cfg, base)
}

// StartGuestRichVariants builds /start Rich Messages tailored for Telegram Guest Mode (answerGuestQuery):
// withMedia uses a cached Telegram file_id or HTTPS banner URL if available, and noMedia renders the
// banner-less Rich /start card. photoURL carries an HTTP(S) banner URL for InlineQueryResultPhoto fallback.
func StartGuestRichVariants(cfg *config.Config, userID int64, userFirstName string) (withMedia *gotgbot.InputRichMessage, noMedia gotgbot.InputRichMessage, photoURL string) {
	markup := GuestStartMarkup(cfg)
	noMedia = gotgbot.InputRichMessage{
		Html: buildStartRichHTML(cfg, userID, userFirstName, "", markup),
	}

	if fid, ok := CachedFileID(cfg.StartMedia); ok {
		if m, mOK := OpenRichPhotoByFileID("banner", fid); mOK {
			rm := gotgbot.InputRichMessage{
				Html:  buildStartRichHTML(cfg, userID, userFirstName, "<img src=\"tg://photo?id=banner\"/>\n", markup),
				Media: []gotgbot.InputRichMessageMedia{m},
			}
			withMedia = &rm
		}
	}

	for _, ref := range []string{cfg.StartMedia} {
		u := strings.TrimSpace(ref)
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			photoURL = u
			if withMedia == nil {
				rm := gotgbot.InputRichMessage{
					Html: buildStartRichHTML(cfg, userID, userFirstName, "<img src=\"tg://photo?id=banner\"/>\n", markup),
					Media: []gotgbot.InputRichMessageMedia{
						{
							Id:    "banner",
							Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByURL(u)},
						},
					},
				}
				withMedia = &rm
			}
			break
		}
	}

	return withMedia, noMedia, photoURL
}

// StartMarkup builds the Welcome button grid (Bot API 10.3 colored inline buttons):
//
//	[ Add Me in your Group ]   primary (blue), full width
//	[ Updates ] [ Support ]    danger (red)
//	[ Developer ] [ Source Code ] danger/primary; Source Code shows the owner contact prompt
//	[ Help & Commands      ]   default (no style), full width
func StartMarkup(cfg *config.Config) gotgbot.InlineKeyboardMarkup {
	return StartMarkupForChat(cfg, true, 0)
}

// StartMarkupForChat builds the Welcome button grid for private chats and groups.
func StartMarkupForChat(cfg *config.Config, isPrivate bool, chatID int64) gotgbot.InlineKeyboardMarkup {
	devRow := []gotgbot.InlineKeyboardButton{
		DevButton(cfg, StyleDanger, false),
	}
	// Source Code replaces the old Website button and opens the owner contact prompt.
	devRow = append(devRow, CallbackButton("Source Code", "source:contact", StyleDanger))

	rows := [][]gotgbot.InlineKeyboardButton{
		{
			URLButton("Add Me in your Group", cfg.AddGroupURL(), StylePrimary),
		},
		{
			URLButton("Updates", cfg.UpdatesURL, StyleDanger),
			URLButton("Support", cfg.SupportURL, StyleDanger),
		},
		devRow,
		{
			CallbackButton("Help & Commands", "help:page:1", ""),
		},
	}

	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

// StartFollowupRichMessage returns the PM instruction prompt as a plain Rich Message paragraph without blockquote.
func StartFollowupRichMessage() gotgbot.InputRichMessage {
	return gotgbot.InputRichMessage{
		Html: "<p>✦ <i>Send the Song name directly in this chat, I'll download it for you, or use /play {song name}</i></p>",
	}
}

// StartFollowupPrompt returns the PM instruction prompt string.
func StartFollowupPrompt() string {
	return "✦ <i>Send the Song name directly in this chat, I'll download it for you, or use /play {song name}</i>"
}

// OwnerHandle extracts the Telegram @username (without "@") from OWNER_URL, or "" if it is not a t.me link.
func OwnerHandle(cfg *config.Config) string {
	u := strings.TrimSpace(cfg.OwnerURL)
	for _, prefix := range []string{"https://t.me/", "http://t.me/", "https://telegram.me/"} {
		if strings.HasPrefix(u, prefix) {
			h := strings.TrimPrefix(u, prefix)
			if i := strings.IndexAny(h, "/?"); i >= 0 {
				h = h[:i]
			}
			return strings.TrimPrefix(h, "@")
		}
	}
	return ""
}
