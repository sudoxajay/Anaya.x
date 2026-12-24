package keyboards

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

const istTimeLayout = "02 Jan 2006 • 15:04"

var istLocation = loadISTLocation()

func loadISTLocation() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+30*60)
}

// FormatISTTime formats t in IST (Asia/Kolkata, +05:30) using "02 Jan 2006 • 15:04".
func FormatISTTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.In(istLocation).Format(istTimeLayout)
}

// GroupMembershipLogEvent describes the bot being added to or removed from a Telegram group.
type GroupMembershipLogEvent struct {
	Added     bool
	Chat      gotgbot.Chat
	Actor     *gotgbot.User
	Timestamp time.Time
}

// StartLogEvent describes a user starting the bot via /start in private chat.
type StartLogEvent struct {
	BotName   string
	User      *gotgbot.User
	StartArg  string
	Timestamp time.Time
}

// GroupMembershipLogRichCard builds the logger group notification card for bot group add/remove events.
func GroupMembershipLogRichCard(ev GroupMembershipLogEvent) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return GroupMembershipLogRichCardFor(nil, ev)
}

// GroupMembershipLogRichCardFor builds the logger group notification card using cfg's icon/emoji settings.
func GroupMembershipLogRichCardFor(cfg *config.Config, ev GroupMembershipLogEvent) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	aiIcon := IconHTML(cfg, "ai")
	header := fmt.Sprintf("<b>%s ʙσᴛ ʀєᴍσᴠєᴅ ғʀσᴍ ɢʀσᴜᴘ</b>", aiIcon)
	actorLabel := "ʀєᴍσᴠєᴅ ʙʏ"
	groupBtnStyle := StyleDanger
	if ev.Added {
		header = fmt.Sprintf("<b>%s ʙσᴛ ᴧᴅᴅєᴅ ᴛσ ɢʀσᴜᴘ</b>", aiIcon)
		actorLabel = "ᴧᴅᴅєᴅ ʙʏ"
		groupBtnStyle = StyleSuccess
	}

	groupName := strings.TrimSpace(ev.Chat.Title)
	if groupName == "" {
		groupName = "Unknown Group"
	}
	groupHandle := formatHandleOrNA(ev.Chat.Username)
	actorMention, actorID, actorIDText, actorHandle, cleanActorUser := resolveLogActor(ev.Actor)

	quoteHTML := strings.Join([]string{
		header,
		"",
		"ɢʀσᴜᴘ ηᴧᴍє: " + EscapeHTML(groupName),
		fmt.Sprintf("ɢʀσᴜᴘ ɪᴅ: <code>%d</code>", ev.Chat.Id),
		"ɢʀσᴜᴘ ᴜsєʀηᴧᴍє: " + EscapeHTML(groupHandle),
		"",
		actorLabel + ": " + actorMention,
		"ᴜsєʀ ɪᴅ: " + actorIDText,
		"ᴜsєʀ ᴜsєʀηᴧᴍє: " + EscapeHTML(actorHandle),
		"",
		"ᴛɪᴍє: <code>" + EscapeHTML(FormatISTTime(ev.Timestamp)) + "</code>",
	}, "<br/>")

	row1 := []gotgbot.InlineKeyboardButton{
		CopyButtonWithIcon(cfg, "btn_copy", "Copy Group ID", strconv.FormatInt(ev.Chat.Id, 10), groupBtnStyle),
	}
	if actorID > 0 {
		row1 = append(row1, CopyButtonWithIcon(cfg, "btn_copy", "Copy User ID", strconv.FormatInt(actorID, 10), StylePrimary))
	}
	rows := [][]gotgbot.InlineKeyboardButton{row1}

	var linkRow []gotgbot.InlineKeyboardButton
	if cleanGroupUser := cleanTelegramHandle(ev.Chat.Username); cleanGroupUser != "" {
		linkRow = append(linkRow, URLButtonWithIcon(cfg, "btn_open", "Open Group", "https://t.me/"+cleanGroupUser, StyleSuccess))
	}
	if cleanActorUser != "" {
		linkRow = append(linkRow, URLButtonWithIcon(cfg, "btn_profile", "User Profile", "https://t.me/"+cleanActorUser, StylePrimary))
	}
	if len(linkRow) > 0 {
		rows = append(rows, linkRow)
	}

	mk := gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
	return RichQuoteWithButtons(quoteHTML, mk), mk
}

// StartLogRichCard builds the premium logger group card when a user starts the bot in PM.
func StartLogRichCard(ev StartLogEvent) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return StartLogRichCardFor(nil, ev)
}

// StartLogRichCardFor builds the PM start logger card using cfg's icon/emoji settings.
func StartLogRichCardFor(cfg *config.Config, ev StartLogEvent) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	botName := strings.TrimSpace(ev.BotName)
	if botName == "" {
		botName = "ANAYA MUSIC"
	}

	userMention, userID, userIDText, userHandle, cleanUser := resolveLogActor(ev.User)
	langCode := "N/A"
	premiumStatus := "No"
	if ev.User != nil {
		if lc := strings.TrimSpace(ev.User.LanguageCode); lc != "" {
			langCode = strings.ToUpper(lc)
		}
		if ev.User.IsPremium {
			premiumStatus = IconHTML(cfg, "brand") + " Yes"
		}
	}

	lines := []string{
		fmt.Sprintf("<b>%s ʙσᴛ sᴛᴧʀᴛєᴅ ɪη ᴘᴍ</b>", IconHTML(cfg, "rocket")),
		"",
		fmt.Sprintf("%s <b>ηᴧᴍє:</b> %s", IconHTML(cfg, "user"), userMention),
		fmt.Sprintf("%s <b>ᴜsєʀ ɪᴅ:</b> %s", IconHTML(cfg, "id"), userIDText),
		fmt.Sprintf("%s <b>ᴜsєʀηᴧᴍє:</b> %s", IconHTML(cfg, "link"), EscapeHTML(userHandle)),
		fmt.Sprintf("%s <b>ʟᴧηɢᴜᴧɢє:</b> <code>%s</code>", IconHTML(cfg, "globe"), EscapeHTML(langCode)),
		fmt.Sprintf("%s <b>ᴘʀєᴍɪᴜᴍ:</b> %s", IconHTML(cfg, "gem"), premiumStatus),
	}
	if arg := strings.TrimSpace(ev.StartArg); arg != "" {
		lines = append(lines, fmt.Sprintf("%s <b>ᴘᴧʏʟσᴧᴅ:</b> <code>%s</code>", IconHTML(cfg, "tag"), EscapeHTML(arg)))
	}
	lines = append(lines,
		"",
		fmt.Sprintf("%s <b>ᴛɪᴍє:</b> <code>%s</code>", IconHTML(cfg, "time"), EscapeHTML(FormatISTTime(ev.Timestamp))),
	)

	var btnRow []gotgbot.InlineKeyboardButton
	if userID > 0 {
		btnRow = append(btnRow, CopyButtonWithIcon(cfg, "btn_copy", "Copy User ID", strconv.FormatInt(userID, 10), StylePrimary))
	}
	if cleanUser != "" {
		btnRow = append(btnRow, URLButtonWithIcon(cfg, "btn_profile", "User Profile", "https://t.me/"+cleanUser, StyleSuccess))
	}
	var mk gotgbot.InlineKeyboardMarkup
	if len(btnRow) > 0 {
		mk = gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{btnRow}}
	}

	bodyHTML := "<blockquote><p>" + strings.Join(lines, "<br/>") + "</p></blockquote>"
	headingHTML := FormatIconHeading(cfg, "brand", botName+" • sᴛᴧʀᴛ ʟσɢ")
	footer := botName + " • Private Start Logger"
	return RichCardWithHTMLHeading(headingHTML, bodyHTML, footer, mk), mk
}

func resolveLogActor(u *gotgbot.User) (mentionHTML string, id int64, idHTML string, handle string, cleanHandle string) {
	if u == nil || u.Id == 0 {
		return "N/A", 0, "N/A", "N/A", ""
	}
	name := DisplayUserName(u)
	if name == "" {
		name = "Unknown"
	}
	cleanHandle = cleanTelegramHandle(u.Username)
	handle = formatHandleOrNA(cleanHandle)
	id = u.Id
	idHTML = fmt.Sprintf("<code>%d</code>", id)
	mentionHTML = MentionHTML(id, name)
	return mentionHTML, id, idHTML, handle, cleanHandle
}

// DisplayUserName returns a user's trimmed full name, falling back to @username when empty.
func DisplayUserName(u *gotgbot.User) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
	if name != "" {
		return name
	}
	if clean := cleanTelegramHandle(u.Username); clean != "" {
		return "@" + clean
	}
	return ""
}

func cleanTelegramHandle(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "@")
}

func formatHandleOrNA(raw string) string {
	clean := cleanTelegramHandle(raw)
	if clean == "" {
		return "N/A"
	}
	return "@" + clean
}
