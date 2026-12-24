package keyboards

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

// Bot API 9.4 / 10.x button styles.
const (
	StylePrimary = "primary" // Blue
	StyleSuccess = "success" // Green
	StyleDanger  = "danger"  // Red
)

var colorCycle = []string{StylePrimary, StyleSuccess, StyleDanger}

var smallCapsMap = map[rune]string{
	'a': "ᴀ", 'b': "ʙ", 'c': "ᴄ", 'd': "ᴅ", 'e': "ᴇ", 'f': "ғ", 'g': "ɢ",
	'h': "ʜ", 'i': "ɪ", 'j': "ᴊ", 'k': "ᴋ", 'l': "ʟ", 'm': "ᴍ", 'n': "ɴ",
	'o': "ᴏ", 'p': "ᴘ", 'q': "ǫ", 'r': "ʀ", 's': "s", 't': "ᴛ", 'u': "ᴜ",
	'v': "ᴠ", 'w': "ᴡ", 'x': "x", 'y': "ʏ", 'z': "ᴢ",
}

// SmallCaps converts ASCII letters to Telegram small-caps typography matching the reference UI.
func SmallCaps(in string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(in) {
		if rep, ok := smallCapsMap[r]; ok {
			b.WriteString(rep)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// MathBold converts ASCII letters and digits into Unicode Mathematical Bold characters (e.g. 𝐀𝐍𝐀𝐘𝐀 𝐌𝐔𝐒𝐈𝐂).
func MathBold(in string) string {
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune('𝐀' + (r - 'A'))
		case r >= 'a' && r <= 'z':
			b.WriteRune('𝐚' + (r - 'a'))
		case r >= '0' && r <= '9':
			b.WriteRune('𝟎' + (r - '0'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BoldSans converts ASCII letters and digits into tall Bold Sans-Serif glyphs (e.g. 𝗔𝗗𝗠𝗜𝗡, 𝗥𝗘𝗦𝗨𝗠𝗘)
// so inside-bubble Rich Buttons look bold, crisp, and larger across all Telegram clients.
func BoldSans(in string) string {
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(0x1D5D4 + (r - 'A'))
		case r >= 'a' && r <= 'z':
			b.WriteRune(0x1D5EE + (r - 'a'))
		case r >= '0' && r <= '9':
			b.WriteRune(0x1D7EC + (r - '0'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ShiftButtonStyle shifts a button style forward along Primary -> Success -> Danger by phase steps.
func ShiftButtonStyle(style string, phase int) string {
	idx := -1
	for i, s := range colorCycle {
		if style == s {
			idx = i
			break
		}
	}
	if idx < 0 {
		return style
	}
	n := len(colorCycle)
	return colorCycle[((idx+phase)%n+n)%n]
}

// ApplyColorPhase clones markup and rotates every colored button style smoothly for live 3s animation.
func ApplyColorPhase(markup gotgbot.InlineKeyboardMarkup, phase int) gotgbot.InlineKeyboardMarkup {
	p := ((phase % len(colorCycle)) + len(colorCycle)) % len(colorCycle)
	if p == 0 || len(markup.InlineKeyboard) == 0 {
		return markup
	}
	rows := make([][]gotgbot.InlineKeyboardButton, len(markup.InlineKeyboard))
	for r, row := range markup.InlineKeyboard {
		newRow := make([]gotgbot.InlineKeyboardButton, len(row))
		copy(newRow, row)
		for c := range newRow {
			newRow[c].Style = ShiftButtonStyle(newRow[c].Style, p)
		}
		rows[r] = newRow
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

var (
	sanitizeProviderRe = regexp.MustCompile(`(?i)\b(ritesh\s*api|yuki\s*api|velox\s*api|anaya\s*api|riteshyt\.in|yukiapi\.site|lrclib\.net|ritesh|yuki|velox|lrclib|anayaapi_[a-z0-9_-]*)\b`)
	sanitizeURLRe      = regexp.MustCompile(`https?://[^\s"']+`)
	sanitizeHTMLDocRe  = regexp.MustCompile(`(?is)(<!doctype\s+html|<html\b).*`)
)

// SanitizeUserError strips internal upstream provider names, URLs, and raw HTML error pages
// before showing an error message to Telegram users.
func SanitizeUserError(err error) string {
	if err == nil {
		return ""
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "groupcall_forbidden") || strings.Contains(lower, "group call has already ended") || strings.Contains(lower, "groupcall_invalid") {
		return "Voice chat has already ended."
	}
	msg := sanitizeHTMLDocRe.ReplaceAllString(err.Error(), "upstream service temporarily unavailable")
	msg = sanitizeURLRe.ReplaceAllString(msg, "upstream")
	msg = sanitizeProviderRe.ReplaceAllString(msg, "music engine")
	msg = strings.TrimSpace(msg)
	if len(msg) > 220 {
		msg = msg[:220] + "..."
	}
	return msg
}

// EscapeHTML safely escapes dynamic text for Telegram HTML parse mode.
func EscapeHTML(in string) string {
	return html.EscapeString(in)
}

// MentionHTML builds a safe HTML mention link using the user's numeric Telegram ID.
func MentionHTML(userID int64, displayName string) string {
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = fmt.Sprintf("%d", userID)
	}
	if userID <= 0 {
		return EscapeHTML(name)
	}
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, userID, EscapeHTML(name))
}

// WithButtonIcon attaches a custom emoji icon ID to btn when Premium Emoji is enabled.
func WithButtonIcon(btn gotgbot.InlineKeyboardButton, cfg *config.Config, slot string) gotgbot.InlineKeyboardButton {
	if id := ButtonIconID(cfg, slot); id != "" {
		btn.IconCustomEmojiId = id
	}
	return btn
}

// URLButton creates a styled URL inline button.
func URLButton(text, url, style string) gotgbot.InlineKeyboardButton {
	return gotgbot.InlineKeyboardButton{
		Text:  text,
		Url:   normalizeButtonURL(url),
		Style: style,
	}
}

// URLButtonWithIcon creates a styled URL inline button with an optional custom emoji icon.
func URLButtonWithIcon(cfg *config.Config, slot, text, url, style string) gotgbot.InlineKeyboardButton {
	return WithButtonIcon(URLButton(text, url, style), cfg, slot)
}

func normalizeButtonURL(raw string) string {
	v := strings.TrimSpace(raw)
	if strings.HasPrefix(v, "@") {
		return "https://t.me/" + strings.TrimPrefix(v, "@")
	}
	return v
}

// CallbackButton creates a styled callback inline button.
func CallbackButton(text, data, style string) gotgbot.InlineKeyboardButton {
	return gotgbot.InlineKeyboardButton{
		Text:         text,
		CallbackData: data,
		Style:        style,
	}
}

// CallbackButtonWithIcon creates a styled callback inline button with an optional custom emoji icon.
func CallbackButtonWithIcon(cfg *config.Config, slot, text, data, style string) gotgbot.InlineKeyboardButton {
	return WithButtonIcon(CallbackButton(text, data, style), cfg, slot)
}

// CopyButton creates a native clipboard copy button (Telegram Bot API CopyTextButton).
func CopyButton(text, copyValue, style string) gotgbot.InlineKeyboardButton {
	return gotgbot.InlineKeyboardButton{
		Text:     text,
		CopyText: &gotgbot.CopyTextButton{Text: copyValue},
		Style:    style,
	}
}

// CopyButtonWithIcon creates a native clipboard copy button with an optional custom emoji icon.
func CopyButtonWithIcon(cfg *config.Config, slot, text, copyValue, style string) gotgbot.InlineKeyboardButton {
	return WithButtonIcon(CopyButton(text, copyValue, style), cfg, slot)
}

// DevButton builds the proportional Developer button.
// If OWNER_URL is configured in .env it uses that URL; otherwise it triggers
// the "dev:info" callback that displays the Owner's Telegram ID.
func DevButton(cfg *config.Config, style string, forceCallback bool) gotgbot.InlineKeyboardButton {
	const label = "Developer"
	if !forceCallback && cfg != nil && cfg.OwnerURL != "" {
		return URLButtonWithIcon(cfg, "btn_dev", label, cfg.OwnerURL, style)
	}
	return CallbackButtonWithIcon(cfg, "btn_dev", label, "dev:info", style)
}

const staticWaveformBar = "» •।।||।|॥||||॥।|॥।|।|॥||||॥।|॥।•"

// ProgressBar renders the static stylized waveform bar for the Now Playing card.
func ProgressBar(_, totalSec int) string {
	if totalSec <= 0 {
		return staticWaveformBar + " LIVE"
	}
	return staticWaveformBar
}

// OpenMediaInput opens a local file path or wraps an HTTP/file_id reference for gotgbot.
func OpenMediaInput(ref string) (gotgbot.InputFileOrString, func(), error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, func() {}, os.ErrNotExist
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return gotgbot.InputFileByURL(ref), func() {}, nil
	}
	f, err := openLocalAssetFile(ref)
	if err != nil {
		return nil, func() {}, err
	}
	return gotgbot.InputFileByReader(filepath.Base(ref), f), func() { _ = f.Close() }, nil
}

// SendPhotoWithMarkup sends a photo (local file or URL) with HTML caption and markup.
// Falls back to plain text if the media cannot be loaded, and automatically swaps DEV
// URL buttons to callback buttons if Telegram rejects tg://user?id= due to privacy settings.
func SendPhotoWithMarkup(
	b *gotgbot.Bot,
	chatID int64,
	mediaRef string,
	caption string,
	markup gotgbot.InlineKeyboardMarkup,
	showAbove bool,
) (*gotgbot.Message, error) {
	input, cleanup, mediaErr := OpenMediaInput(mediaRef)
	if mediaErr == nil {
		defer cleanup()
		msg, err := b.SendPhoto(chatID, input, &gotgbot.SendPhotoOpts{
			Caption:               caption,
			ParseMode:             "HTML",
			ShowCaptionAboveMedia: showAbove,
			ReplyMarkup:           markup,
		})
		if err == nil {
			return msg, nil
		}
		if ShouldFallbackCustomEmoji(err, caption) {
			safeCap := StripCustomEmojiHTML(caption)
			safeMK := StripButtonCustomEmojiIDs(markup)
			input2, cleanup2, err2 := OpenMediaInput(mediaRef)
			if err2 == nil {
				defer cleanup2()
				if msg2, sendErr := b.SendPhoto(chatID, input2, &gotgbot.SendPhotoOpts{
					Caption:               safeCap,
					ParseMode:             "HTML",
					ShowCaptionAboveMedia: showAbove,
					ReplyMarkup:           safeMK,
				}); sendErr == nil {
					return msg2, nil
				}
			}
		}
		if isButtonUserError(err) {
			safeMarkup := replaceDevURLWithCallback(markup)
			input2, cleanup2, err2 := OpenMediaInput(mediaRef)
			if err2 == nil {
				defer cleanup2()
				return b.SendPhoto(chatID, input2, &gotgbot.SendPhotoOpts{
					Caption:               caption,
					ParseMode:             "HTML",
					ShowCaptionAboveMedia: showAbove,
					ReplyMarkup:           safeMarkup,
				})
			}
		}
	}

	msg, err := b.SendMessage(chatID, caption, &gotgbot.SendMessageOpts{
		ParseMode:   "HTML",
		ReplyMarkup: markup,
	})
	if err != nil && ShouldFallbackCustomEmoji(err, caption) {
		return b.SendMessage(chatID, StripCustomEmojiHTML(caption), &gotgbot.SendMessageOpts{
			ParseMode:   "HTML",
			ReplyMarkup: StripButtonCustomEmojiIDs(markup),
		})
	}
	if err != nil && isButtonUserError(err) {
		return b.SendMessage(chatID, caption, &gotgbot.SendMessageOpts{
			ParseMode:   "HTML",
			ReplyMarkup: replaceDevURLWithCallback(markup),
		})
	}
	return msg, err
}

var retryAfterRe = regexp.MustCompile(`(?i)retry after\s+(\d+)`)

// RetryAfterSeconds extracts Telegram's FloodWait retry delay in seconds from err if present.
func RetryAfterSeconds(err error) int {
	if err == nil {
		return 0
	}
	m := retryAfterRe.FindStringSubmatch(err.Error())
	if len(m) == 2 {
		if sec, convErr := strconv.Atoi(m[1]); convErr == nil && sec > 0 {
			return sec
		}
	}
	if strings.Contains(err.Error(), "429") || strings.Contains(strings.ToLower(err.Error()), "too many requests") {
		return 5
	}
	return 0
}

// IsMessageGoneError reports whether Telegram indicated the target message or chat can no longer be edited.
func IsMessageGoneError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "message to edit not found") ||
		strings.Contains(lower, "message_id_invalid") ||
		strings.Contains(lower, "message can't be edited") ||
		strings.Contains(lower, "chat not found") ||
		strings.Contains(lower, "bot was kicked")
}

// IsEditSupersededError reports whether Telegram canceled an edit because a newer edit request superseded it.
func IsEditSupersededError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "canceled by new edit message request") ||
		strings.Contains(lower, "cancelled by new edit message request")
}

func isButtonUserError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "BUTTON_USER_INVALID") || strings.Contains(msg, "BUTTON_USER_PRIVACY_RESTRICTED")
}

func replaceDevURLWithCallback(markup gotgbot.InlineKeyboardMarkup) gotgbot.InlineKeyboardMarkup {
	rows := make([][]gotgbot.InlineKeyboardButton, len(markup.InlineKeyboard))
	for i, row := range markup.InlineKeyboard {
		newRow := make([]gotgbot.InlineKeyboardButton, len(row))
		copy(newRow, row)
		for j, btn := range newRow {
			if strings.HasPrefix(btn.Url, "tg://user?id=") {
				rep := CallbackButton(btn.Text, "dev:info", btn.Style)
				rep.IconCustomEmojiId = btn.IconCustomEmojiId
				newRow[j] = rep
			}
		}
		rows[i] = newRow
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// StripButtonStyles removes Bot API 9.4+ button styles (primary/success/danger) as a plain fallback.
func StripButtonStyles(markup gotgbot.InlineKeyboardMarkup) gotgbot.InlineKeyboardMarkup {
	return stripButtonStyles(markup)
}

// stripButtonStyles removes Bot API 9.4+ button styles (primary/success/danger) as a plain fallback.
func stripButtonStyles(markup gotgbot.InlineKeyboardMarkup) gotgbot.InlineKeyboardMarkup {
	rows := make([][]gotgbot.InlineKeyboardButton, len(markup.InlineKeyboard))
	for i, row := range markup.InlineKeyboard {
		newRow := make([]gotgbot.InlineKeyboardButton, len(row))
		copy(newRow, row)
		for j := range newRow {
			newRow[j].Style = ""
		}
		rows[i] = newRow
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}
