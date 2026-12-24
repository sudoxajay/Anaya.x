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

	boltIcon := IconHTML(cfg, "bolt")
	headphoneIcon := IconHTML(cfg, "headphones")
	brandIcon := IconHTML(cfg, "brand")

	var card strings.Builder
	fmt.Fprintf(&card, "<p><code>%s  •  MUSIC</code></p>\n", EscapeHTML(brand))
	fmt.Fprintf(&card, "<p>%s <code>A NEW SOUND EXPERIENCE</code></p>\n", boltIcon)
	card.WriteString("<p><code>BORN TO PLAY MUSIC</code></p>\n")

	sign := ""
	if n := strings.TrimSpace(cfg.OwnerName); n != "" {
		sign = fmt.Sprintf("<p><code>- %s</code></p>\n", EscapeHTML(n))
	}

	return fmt.Sprintf(
		"%s"+
			"<h2>Welcome To <a href=\"%s\">%s</a>!!</h2>\n"+
			"<blockquote>\n%s</blockquote>\n"+
			"<aside>❝ %s ʜᴇʏ, %s ❞</aside>\n"+
			"<blockquote><p>Enjoy Premium and unlimited Listening experience with %s Bot %s</p>\n%s</blockquote>\n"+
			"%s",
		imgTag,
		EscapeHTML(cfg.AddGroupURL()),
		EscapeHTML(botName),
		card.String(),
		headphoneIcon,
		mention,
		EscapeHTML(botName),
		brandIcon,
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
			"❝ %s ʜᴇʏ, %s ❞\n\n"+
			"Enjoy Premium and unlimited Listening experience with %s Bot %s",
		EscapeHTML(cfg.BotName()),
		IconHTML(cfg, "headphones"),
		mention,
		EscapeHTML(cfg.BotName()),
		IconHTML(cfg, "brand"),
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
			"%s <code>A NEW SOUND EXPERIENCE</code>\n"+
			"<code>BORN TO PLAY MUSIC</code></blockquote>\n\n"+
			"❝ %s ʜᴇʏ, %s ❞\n\n"+
			"<blockquote>Enjoy Premium and unlimited Listening experience with %s Bot %s%s</blockquote>",
		EscapeHTML(cfg.AddGroupURL()),
		EscapeHTML(botName),
		EscapeHTML(brand),
		IconHTML(cfg, "bolt"),
		IconHTML(cfg, "headphones"),
		mention,
		EscapeHTML(botName),
		IconHTML(cfg, "brand"),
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
					newRow[j] = URLButtonWithIcon(cfg, "btn_help", btn.Text, cfg.HelpDeepLinkURL(), btn.Style)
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
//	[ Add Me in your Group ]      danger (red), full width
//	[ Updates ] [ Support ]       success (green)
//	[ Developer ] [ Source Code ] success (green)
//	[ Help & Commands      ]      default (dark), full width
func StartMarkup(cfg *config.Config) gotgbot.InlineKeyboardMarkup {
	return StartMarkupForChat(cfg, true, 0)
}

// StartMarkupForChat builds the Welcome button grid for private chats and groups.
func StartMarkupForChat(cfg *config.Config, _ bool, _ int64) gotgbot.InlineKeyboardMarkup {
	devRow := []gotgbot.InlineKeyboardButton{
		DevButton(cfg, StyleSuccess, false),
	}
	// Source Code opens the owner contact prompt.
	devRow = append(devRow, CallbackButtonWithIcon(cfg, "btn_source", "Source Code", "source:contact", StyleSuccess))

	rows := [][]gotgbot.InlineKeyboardButton{
		{
			URLButtonWithIcon(cfg, "btn_add_group", "Add Me in your Group", cfg.AddGroupURL(), StyleDanger),
		},
		{
			URLButtonWithIcon(cfg, "btn_updates", "Updates", cfg.UpdatesURL, StyleSuccess),
			URLButtonWithIcon(cfg, "btn_support", "Support", cfg.SupportURL, StyleSuccess),
		},
		devRow,
		{
			CallbackButtonWithIcon(cfg, "btn_help", "Help & Commands", "help:page:1", ""),
		},
	}

	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: rows,
	}
}

// StartFollowupRichMessage returns the PM instruction prompt as a plain Rich Message paragraph without blockquote.
func StartFollowupRichMessage() gotgbot.InputRichMessage {
	return StartFollowupRichMessageFor(nil)
}

// StartFollowupRichMessageFor returns the PM instruction prompt using cfg's icon/emoji settings.
func StartFollowupRichMessageFor(cfg *config.Config) gotgbot.InputRichMessage {
	return gotgbot.InputRichMessage{
		Html: fmt.Sprintf("<p>%s <i>Send the Song name directly in this chat, I'll download it for you, or use /play {song name}</i></p>", IconHTML(cfg, "brand")),
	}
}

// StartFollowupPrompt returns the PM instruction prompt string.
func StartFollowupPrompt() string {
	return StartFollowupPromptFor(nil)
}

// StartFollowupPromptFor returns the PM instruction prompt string using cfg's icon/emoji settings.
func StartFollowupPromptFor(cfg *config.Config) string {
	return fmt.Sprintf("%s <i>Send the Song name directly in this chat, I'll download it for you, or use /play {song name}</i>", IconHTML(cfg, "brand"))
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
