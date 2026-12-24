package keyboards

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/music"
)

func uniqueMarkups(candidates ...gotgbot.InlineKeyboardMarkup) []gotgbot.InlineKeyboardMarkup {
	out := make([]gotgbot.InlineKeyboardMarkup, 0, len(candidates))
	for _, cand := range candidates {
		dup := false
		for _, prev := range out {
			if reflect.DeepEqual(prev, cand) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, cand)
		}
	}
	return out
}

func isValidButtonURL(raw string) bool {
	u := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "tg://")
}

func guestBotName(cfg *config.Config) string {
	if cfg != nil && strings.TrimSpace(cfg.BotName()) != "" {
		return cfg.BotName()
	}
	return "ANAYA MUSIC"
}

// SanitizeGuestMarkup converts any WebApp buttons (forbidden by Telegram inside inline/guest
// queries and non-PM chats) into safe t.me/https URL buttons and drops empty/invalid buttons.
func SanitizeGuestMarkup(cfg *config.Config, markup gotgbot.InlineKeyboardMarkup) gotgbot.InlineKeyboardMarkup {
	rows := make([][]gotgbot.InlineKeyboardButton, 0, len(markup.InlineKeyboard))
	for _, row := range markup.InlineKeyboard {
		cleanRow := make([]gotgbot.InlineKeyboardButton, 0, len(row))
		for _, btn := range row {
			if btn.WebApp != nil {
				target := strings.TrimSpace(btn.WebApp.Url)
				if !isValidButtonURL(target) {
					continue
				}
				converted := URLButton(btn.Text, target, btn.Style)
				converted.IconCustomEmojiId = btn.IconCustomEmojiId
				btn = converted
			}
			if btn.Url != "" && !isValidButtonURL(btn.Url) {
				continue
			}
			hasAction := btn.Url != "" ||
				btn.CallbackData != "" ||
				(btn.CopyText != nil && btn.CopyText.Text != "") ||
				btn.SwitchInlineQuery != nil ||
				btn.SwitchInlineQueryCurrentChat != nil
			if !hasAction {
				continue
			}
			cleanRow = append(cleanRow, btn)
		}
		if len(cleanRow) > 0 {
			rows = append(rows, cleanRow)
		}
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// StripInlineLocalMedia removes unuploaded reader-backed media from a Rich Message
// (unsupported in inline/guest message edits and answerGuestQuery) while preserving
// cached Telegram file_ids and HTTP(S) URLs.
func StripInlineLocalMedia(rm gotgbot.InputRichMessage) gotgbot.InputRichMessage {
	if len(rm.Media) == 0 {
		return rm
	}
	for _, m := range rm.Media {
		if photo, ok := m.Media.(gotgbot.InputMediaPhoto); ok {
			if fr, ok := photo.Media.(*gotgbot.FileReader); ok && fr.Data != nil {
				stripped := rm
				stripped.Html = stripRichMediaTags(rm.Html)
				stripped.Media = nil
				return stripped
			}
		}
	}
	return rm
}

// AnswerGuestRich answers a Telegram Guest Mode query (Bot API 10.0) using Rich Message cards
// and progressively falls back across media removal, ReplyMarkup separation, photo card, plain
// HTML, and bare minimal markup so guest queries never go silent due to formatting limits.
func AnswerGuestRich(
	b *gotgbot.Bot,
	cfg *config.Config,
	guestQueryID string,
	title string,
	withMedia *gotgbot.InputRichMessage,
	noMedia gotgbot.InputRichMessage,
	photoURL string,
	fallbackHTML string,
	markup gotgbot.InlineKeyboardMarkup,
) error {
	if guestQueryID == "" || b == nil {
		return nil
	}
	if strings.TrimSpace(title) == "" {
		title = guestBotName(cfg)
	}

	cleanMK := SanitizeGuestMarkup(cfg, markup)
	safeMK := replaceDevURLWithCallback(cleanMK)
	mkChain := uniqueMarkups(cleanMK, safeMK, stripButtonStyles(safeMK))

	tryRichArticle := func(rm gotgbot.InputRichMessage, attachMK *gotgbot.InlineKeyboardMarkup) error {
		res := gotgbot.InlineQueryResultArticle{
			Id:                  "1",
			Title:               title,
			InputMessageContent: gotgbot.InputRichMessageContent{RichMessage: rm},
			ReplyMarkup:         attachMK,
		}
		_, err := b.AnswerGuestQuery(guestQueryID, res, nil)
		if err != nil && ShouldFallbackCustomEmoji(err, rm.Html) {
			cleanRM := rm
			cleanRM.Html = StripCustomEmojiHTML(rm.Html)
			res.InputMessageContent = gotgbot.InputRichMessageContent{RichMessage: cleanRM}
			if attachMK != nil {
				rep := StripButtonCustomEmojiIDs(*attachMK)
				res.ReplyMarkup = &rep
			}
			_, err = b.AnswerGuestQuery(guestQueryID, res, nil)
		}
		if err != nil && isButtonUserError(err) {
			safeRM := rm
			safeRM.Html = replaceRichDevURLWithCallback(rm.Html)
			res.InputMessageContent = gotgbot.InputRichMessageContent{RichMessage: safeRM}
			if attachMK != nil {
				rep := replaceDevURLWithCallback(*attachMK)
				res.ReplyMarkup = &rep
			}
			_, err = b.AnswerGuestQuery(guestQueryID, res, nil)
		}
		return err
	}

	var lastErr error
	if withMedia != nil {
		if err := tryRichArticle(*withMedia, nil); err == nil {
			return nil
		} else {
			lastErr = err
			slog.Debug("guest rich card with media refused, trying rich card without media", "error", err)
		}
	}

	// Prefer RichMessage without media next so buttons stay inside the message bubble when supported.
	if err := tryRichArticle(noMedia, nil); err == nil {
		return nil
	} else {
		lastErr = err
		slog.Debug("guest rich card with embedded buttons refused, trying rich body + ReplyMarkup", "error", err)
	}

	// If <tg-button-row> inside InputRichMessageContent is rejected, try clean Rich HTML + ReplyMarkup.
	strippedHTML := stripRichButtonTags(stripRichMediaTags(noMedia.Html))
	if strippedHTML != "" && ContainsRichButtons(noMedia.Html) {
		plainRich := gotgbot.InputRichMessage{Html: strippedHTML, IsRtl: noMedia.IsRtl}
		for _, mk := range mkChain {
			mkCopy := mk
			var rmPtr *gotgbot.InlineKeyboardMarkup
			if len(mkCopy.InlineKeyboard) > 0 {
				rmPtr = &mkCopy
			}
			if err := tryRichArticle(plainRich, rmPtr); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
	}

	if photoURL != "" && isValidButtonURL(photoURL) {
		for _, mk := range mkChain {
			mkCopy := mk
			var rmPtr *gotgbot.InlineKeyboardMarkup
			if len(mkCopy.InlineKeyboard) > 0 {
				rmPtr = &mkCopy
			}
			res := gotgbot.InlineQueryResultPhoto{
				Id:           "1",
				PhotoUrl:     photoURL,
				ThumbnailUrl: photoURL,
				Title:        title,
				Caption:      truncateRunes(fallbackHTML, 1024),
				ParseMode:    "HTML",
				ReplyMarkup:  rmPtr,
			}
			if _, err := b.AnswerGuestQuery(guestQueryID, res, nil); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
		slog.Warn("guest photo card refused, falling back to plain HTML", "error", lastErr)
	}

	if strings.TrimSpace(fallbackHTML) == "" {
		fallbackHTML = richHTMLToLegacyHTML(noMedia.Html)
	}
	if strings.TrimSpace(fallbackHTML) == "" {
		fallbackHTML = EscapeHTML(title)
	}

	for _, mk := range mkChain {
		mkCopy := mk
		var rmPtr *gotgbot.InlineKeyboardMarkup
		if len(mkCopy.InlineKeyboard) > 0 {
			rmPtr = &mkCopy
		}
		res := gotgbot.InlineQueryResultArticle{
			Id:    "1",
			Title: title,
			InputMessageContent: gotgbot.InputTextMessageContent{
				MessageText:        truncateRunes(fallbackHTML, 4096),
				ParseMode:          "HTML",
				LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
			},
			ReplyMarkup: rmPtr,
		}
		if _, err := b.AnswerGuestQuery(guestQueryID, res, nil); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}

	// Final guaranteed bare fallback if every markup variant was rejected.
	if len(cleanMK.InlineKeyboard) > 0 {
		resBare := gotgbot.InlineQueryResultArticle{
			Id:    "1",
			Title: title,
			InputMessageContent: gotgbot.InputTextMessageContent{
				MessageText:        truncateRunes(fallbackHTML, 4096),
				ParseMode:          "HTML",
				LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
			},
		}
		if _, err := b.AnswerGuestQuery(guestQueryID, resBare, nil); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}

	return lastErr
}

// AnswerGuestStart answers a Telegram Guest Mode query with the /start welcome card.
func AnswerGuestStart(b *gotgbot.Bot, cfg *config.Config, guestQueryID string, userID int64, userFirstName string) error {
	withMedia, noMedia, photoURL := StartGuestRichVariants(cfg, userID, userFirstName)
	markup := GuestStartMarkup(cfg)
	caption := StartGuestCaption(cfg, userID, userFirstName)
	return AnswerGuestRich(b, cfg, guestQueryID, guestBotName(cfg), withMedia, noMedia, photoURL, caption, markup)
}

// AnswerGuestHelp answers a Guest Mode help request (`@bot help`) with the interactive Help panel.
func AnswerGuestHelp(b *gotgbot.Bot, cfg *config.Config, guestQueryID string, page int) error {
	if page < 1 || page > 2 {
		page = 1
	}
	var supportURL, helpImg string
	if cfg != nil {
		supportURL = cfg.SupportURL
		helpImg = cfg.HelpImage
	}
	var baseMK gotgbot.InlineKeyboardMarkup
	if cfg != nil {
		baseMK = HelpPageMarkup(cfg, page)
	}
	markup := SanitizeGuestMarkup(cfg, baseMK)

	var withMedia *gotgbot.InputRichMessage
	var photoURL string
	linkIcon := IconHTML(cfg, "link")
	crownIcon := IconHTML(cfg, "crown")
	globeIcon := IconHTML(cfg, "globe")
	if fid, ok := CachedFileID(helpImg); ok {
		if m, mOK := OpenRichPhotoByFileID("help_banner", fid); mOK {
			rm := gotgbot.InputRichMessage{
				Html: fmt.Sprintf(
					"<img src=\"tg://photo?id=help_banner\"/>\n<blockquote>\n<p>%s ᴀsᴋ ʏᴏᴜʀ ᴅᴏᴜʙᴛs ᴀᴛ <a href=\"%s\">sᴜᴘᴘᴏʀᴛ ᴄʜᴀᴛ</a><br/>✧ ʜᴇʟᴘ ᴅᴇᴛᴀɪʟs ✧<br/>ᴄʜᴏᴏsᴇ ᴛʜᴇ ᴄᴀᴛᴇɢᴏʀʏ ғᴏʀ ᴡʜɪᴄʜ ʏᴏᴜ ᴡᴀɴɴᴀ ɢᴇᴛ ʜᴇʟᴘ. %s ᴠɪᴘ-sᴛʏʟᴇ sᴜᴘᴘᴏʀᴛ: ᴘʀɪᴏʀɪᴛʏ ʜᴇʟᴘ, ᴀɴʏᴛɪᴍᴇ. %s ʟᴀɴɢᴜᴀɢᴇs: ᴀᴠᴀɪʟᴀʙʟᴇ ɪɴ 7 ʟᴀɴɢᴜᴀɢᴇs. ᴀʟʟ ᴄᴏᴍᴍᴀɴᴅs ᴄᴀɴ ʙᴇ ᴜsᴇᴅ ᴡɪᴛʜ: /</p>\n</blockquote>\n%s",
					linkIcon,
					EscapeHTML(supportURL),
					crownIcon,
					globeIcon,
					RichButtonsFromMarkup(markup, ""),
				),
				Media: []gotgbot.InputRichMessageMedia{m},
			}
			withMedia = &rm
		}
	}
	if strings.HasPrefix(strings.TrimSpace(helpImg), "https://") {
		photoURL = strings.TrimSpace(helpImg)
	}

	noMedia := gotgbot.InputRichMessage{
		Html: fmt.Sprintf(
			"<blockquote>\n<p>%s ᴀsᴋ ʏᴏᴜʀ ᴅᴏᴜʙᴛs ᴀᴛ <a href=\"%s\">sᴜᴘᴘᴏʀᴛ ᴄʜᴀᴛ</a><br/>✧ ʜᴇʟᴘ ᴅᴇᴛᴀɪʟs ✧<br/>ᴄʜᴏᴏsᴇ ᴛʜᴇ ᴄᴀᴛᴇɢᴏʀʏ ғᴏʀ ᴡʜɪᴄʜ ʏᴏᴜ ᴡᴀɴɴᴀ ɢᴇᴛ ʜᴇʟᴘ. %s ᴠɪᴘ-sᴛʏʟᴇ sᴜᴘᴘᴏʀᴛ: ᴘʀɪᴏʀɪᴛʏ ʜᴇʟᴘ, ᴀɴʏᴛɪᴍᴇ. %s ʟᴀɴɢᴜᴀɢᴇs: ᴀᴠᴀɪʟᴀʙʟᴇ ɪɴ 7 ʟᴀɴɢᴜᴀɢᴇs. ᴀʟʟ ᴄᴏᴍᴍᴀɴᴅs ᴄᴀɴ ʙᴇ ᴜsᴇᴅ ᴡɪᴛʜ: /</p>\n</blockquote>\n%s",
			linkIcon,
			EscapeHTML(supportURL),
			crownIcon,
			globeIcon,
			RichButtonsFromMarkup(markup, ""),
		),
	}

	return AnswerGuestRich(b, cfg, guestQueryID, guestBotName(cfg)+" • Help", withMedia, noMedia, photoURL, HelpCaption(cfg), markup)
}

func isPublicSafeImageURL(raw string) bool {
	u := strings.TrimSpace(raw)
	if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		return false
	}
	low := strings.ToLower(u)
	return !strings.Contains(low, "api_key=") && !strings.Contains(low, "key=") && !strings.Contains(low, "token=")
}

// AnswerGuestSong answers a Guest Mode `@bot <song>` query with track details and quick MP3 / Add Group actions.
func AnswerGuestSong(b *gotgbot.Bot, cfg *config.Config, guestQueryID string, tr *music.Track) error {
	if tr == nil {
		return AnswerGuestQuote(b, cfg, guestQueryID, "Track Not Found", TrackNotFoundQuoteHTML(cfg))
	}
	botName := guestBotName(cfg)

	artist := strings.TrimSpace(tr.Artist)
	if artist == "" {
		artist = "Unknown Artist"
	}
	dur := strings.TrimSpace(tr.DurationText)
	if dur == "" {
		dur = music.FormatDuration(tr.DurationSec)
	}

	var rows [][]gotgbot.InlineKeyboardButton
	var row1 []gotgbot.InlineKeyboardButton
	if cfg != nil && tr.ID != "" {
		row1 = append(row1, URLButtonWithIcon(cfg, "btn_download", ButtonLabel(cfg, "btn_download", "music", "Get MP3 in PM"), cfg.BotDeepLink("song_"+tr.ID), StylePrimary))
	}
	if isValidButtonURL(tr.URL) {
		row1 = append(row1, URLButtonWithIcon(cfg, "btn_play", ButtonLabel(cfg, "btn_play", "play", "Open Track"), tr.URL, StyleSuccess))
	}
	if len(row1) > 0 {
		rows = append(rows, row1)
	}
	var row2 []gotgbot.InlineKeyboardButton
	if cfg != nil {
		row2 = append(row2, URLButtonWithIcon(cfg, "btn_add_group", ButtonLabel(cfg, "btn_add_group", "speaker", "Add Me to Play in VC"), cfg.AddGroupURL(), StyleDanger))
	}
	if len(row2) > 0 {
		rows = append(rows, row2)
	}
	markup := SanitizeGuestMarkup(cfg, gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows})

	bodyHTML := fmt.Sprintf(
		"<blockquote><p>%s <b>%s</b><br/><br/>%s <b>ᴧʀᴛɪsᴛ:</b> %s<br/>%s <b>ᴅᴜʀᴧᴛɪση:</b> <code>%s</code><br/><br/>%s <i>Tap <b>Get MP3 in PM</b> for instant audio, or add me to play in Voice Chat!</i></p></blockquote>",
		IconHTML(cfg, "music"),
		EscapeHTML(tr.Title),
		IconHTML(cfg, "mic"),
		EscapeHTML(artist),
		IconHTML(cfg, "time"),
		EscapeHTML(dur),
		IconHTML(cfg, "brand"),
	)
	headingHTML := FormatIconHeading(cfg, "notes", tr.Title)
	noMedia := RichCardWithHTMLHeading(headingHTML, bodyHTML, botName+" • Guest Mode", markup)

	var withMedia *gotgbot.InputRichMessage
	var photoURL string
	if isPublicSafeImageURL(tr.Thumbnail) {
		photoURL = strings.TrimSpace(tr.Thumbnail)
		rm := RichCardWithHTMLHeading(headingHTML, "<img src=\"tg://photo?id=thumb\"/>\n"+bodyHTML, botName+" • Guest Mode", markup)
		rm.Media = []gotgbot.InputRichMessageMedia{{
			Id:    "thumb",
			Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByURL(photoURL)},
		}}
		withMedia = &rm
	}

	return AnswerGuestRich(b, cfg, guestQueryID, tr.Title, withMedia, noMedia, photoURL, richHTMLToLegacyHTML(noMedia.Html), markup)
}

// AnswerGuestLyrics answers a Guest Mode `@bot lyrics <song>` query with clean expandable lyrics.
func AnswerGuestLyrics(b *gotgbot.Bot, cfg *config.Config, guestQueryID, title, artist, lyricsBody string) error {
	botName := guestBotName(cfg)
	var rows [][]gotgbot.InlineKeyboardButton
	if cfg != nil {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			URLButtonWithIcon(cfg, "btn_add_group", "Add Me in your Group", cfg.AddGroupURL(), StylePrimary),
			URLButtonWithIcon(cfg, "btn_support", "Support", cfg.SupportURL, StyleDanger),
		})
	}
	markup := SanitizeGuestMarkup(cfg, gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows})

	if len(lyricsBody) > 3800 {
		lyricsBody = lyricsBody[:3800] + "\n..."
	}
	heading := title
	if strings.TrimSpace(artist) != "" {
		heading += " — " + artist
	}
	body := fmt.Sprintf("<blockquote expandable><p>%s</p></blockquote>", strings.ReplaceAll(EscapeHTML(lyricsBody), "\n", "<br/>"))
	noMedia := RichCardWithHTMLHeading(FormatIconHeading(cfg, "lyrics", heading), body, botName+" • Lyrics", markup)
	return AnswerGuestRich(b, cfg, guestQueryID, heading, nil, noMedia, "", richHTMLToLegacyHTML(noMedia.Html), markup)
}

// AnswerGuestQuote answers a Guest Mode query with a clean compact blockquote card.
func AnswerGuestQuote(b *gotgbot.Bot, cfg *config.Config, guestQueryID, title, quoteHTML string) error {
	var rows [][]gotgbot.InlineKeyboardButton
	if cfg != nil {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			URLButtonWithIcon(cfg, "btn_add_group", "Add Me in your Group", cfg.AddGroupURL(), StylePrimary),
			URLButtonWithIcon(cfg, "btn_help", "Commands", cfg.HelpDeepLinkURL(), StyleSuccess),
		})
	}
	markup := SanitizeGuestMarkup(cfg, gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows})
	noMedia := RichQuoteWithButtons(quoteHTML, markup)
	return AnswerGuestRich(b, cfg, guestQueryID, title, nil, noMedia, "", richHTMLToLegacyHTML(noMedia.Html), markup)
}

// EditInlineGuestRich updates an inline/guest message identified by inlineMsgID, keeping markup
// inline-safe and falling back cleanly from RichMessage + embedded buttons -> RichMessage + ReplyMarkup -> HTML.
func EditInlineGuestRich(b *gotgbot.Bot, cfg *config.Config, inlineMsgID string, rm gotgbot.InputRichMessage, markup gotgbot.InlineKeyboardMarkup) error {
	if b == nil || inlineMsgID == "" {
		return nil
	}
	cleanMK := SanitizeGuestMarkup(cfg, markup)
	safeMK := replaceDevURLWithCallback(cleanMK)
	inlineRM := StripInlineLocalMedia(rm)

	opts := &gotgbot.EditMessageTextOpts{
		InlineMessageId: inlineMsgID,
		RichMessage:     &inlineRM,
	}
	if !ContainsRichButtonRows(inlineRM.Html) && len(cleanMK.InlineKeyboard) > 0 {
		opts.ReplyMarkup = cleanMK
	}
	_, _, err := b.EditMessageText(opts)
	if err == nil || strings.Contains(err.Error(), "message is not modified") {
		return nil
	}
	if RetryAfterSeconds(err) > 0 || IsMessageGoneError(err) || IsEditSupersededError(err) {
		return err
	}

	if ShouldFallbackCustomEmoji(err, inlineRM.Html) {
		inlineRM.Html = StripCustomEmojiHTML(inlineRM.Html)
		cleanMK = StripButtonCustomEmojiIDs(cleanMK)
		safeMK = StripButtonCustomEmojiIDs(safeMK)
		opts.RichMessage = &inlineRM
		if !ContainsRichButtonRows(inlineRM.Html) && len(cleanMK.InlineKeyboard) > 0 {
			opts.ReplyMarkup = cleanMK
		}
		if _, _, cleanErr := b.EditMessageText(opts); cleanErr == nil || strings.Contains(cleanErr.Error(), "message is not modified") {
			return nil
		}
	}

	// Retry Rich body without <tg-button-row> + ReplyMarkup when inline Rich buttons fail.
	strippedHTML := stripRichButtonTags(stripRichMediaTags(inlineRM.Html))
	if strippedHTML != "" {
		noBtnRM := gotgbot.InputRichMessage{Html: strippedHTML, IsRtl: inlineRM.IsRtl}
		for _, mk := range uniqueMarkups(cleanMK, safeMK, stripButtonStyles(safeMK)) {
			_, _, err2 := b.EditMessageText(&gotgbot.EditMessageTextOpts{
				InlineMessageId: inlineMsgID,
				RichMessage:     &noBtnRM,
				ReplyMarkup:     mk,
			})
			if err2 == nil || strings.Contains(err2.Error(), "message is not modified") {
				return nil
			}
		}
	}

	legacy := richHTMLToLegacyHTML(inlineRM.Html)
	if strings.TrimSpace(legacy) == "" {
		legacy = IconText(cfg, "brand")
	}
	for _, mk := range uniqueMarkups(safeMK, stripButtonStyles(safeMK)) {
		_, _, err3 := b.EditMessageText(&gotgbot.EditMessageTextOpts{
			InlineMessageId: inlineMsgID,
			Text:            truncateRunes(legacy, 4090),
			ParseMode:       "HTML",
			ReplyMarkup:     mk,
		})
		if err3 == nil || strings.Contains(err3.Error(), "message is not modified") {
			return nil
		}
		err = err3
	}
	return err
}
