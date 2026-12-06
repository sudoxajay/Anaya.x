package keyboards

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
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
	header := "<b>🤖 ʙσᴛ ʀєᴍσᴠєᴅ ғʀσᴍ ɢʀσᴜᴘ</b>"
	actorLabel := "ʀєᴍσᴠєᴅ ʙʏ"
	groupBtnStyle := StyleDanger
	if ev.Added {
		header = "<b>🤖 ʙσᴛ ᴧᴅᴅєᴅ ᴛσ ɢʀσᴜᴘ</b>"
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
		CopyButton("Copy Group ID", strconv.FormatInt(ev.Chat.Id, 10), groupBtnStyle),
	}
	if actorID > 0 {
		row1 = append(row1, CopyButton("Copy User ID", strconv.FormatInt(actorID, 10), StylePrimary))
	}
	rows := [][]gotgbot.InlineKeyboardButton{row1}

	var linkRow []gotgbot.InlineKeyboardButton
	if cleanGroupUser := cleanTelegramHandle(ev.Chat.Username); cleanGroupUser != "" {
		linkRow = append(linkRow, URLButton("Open Group", "https://t.me/"+cleanGroupUser, StyleSuccess))
	}
	if cleanActorUser != "" {
		linkRow = append(linkRow, URLButton("User Profile", "https://t.me/"+cleanActorUser, StylePrimary))
	}
	if len(linkRow) > 0 {
		rows = append(rows, linkRow)
	}

	mk := gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
	return RichQuoteWithButtons(quoteHTML, mk), mk
}

// StartLogRichCard builds the premium logger group card when a user starts the bot in PM.
func StartLogRichCard(ev StartLogEvent) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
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
			premiumStatus = "✨ Yes"
		}
	}

	lines := []string{
		"<b>🚀 ʙσᴛ sᴛᴧʀᴛєᴅ ɪη ᴘᴍ</b>",
		"",
		"👤 <b>ηᴧᴍє:</b> " + userMention,
		"🆔 <b>ᴜsєʀ ɪᴅ:</b> " + userIDText,
		"🔗 <b>ᴜsєʀηᴧᴍє:</b> " + EscapeHTML(userHandle),
		"🌐 <b>ʟᴧηɢᴜᴧɢє:</b> <code>" + EscapeHTML(langCode) + "</code>",
		"💎 <b>ᴘʀєᴍɪᴜᴍ:</b> " + premiumStatus,
	}
	if arg := strings.TrimSpace(ev.StartArg); arg != "" {
		lines = append(lines, "🏷 <b>ᴘᴧʏʟσᴧᴅ:</b> <code>"+EscapeHTML(arg)+"</code>")
	}
	lines = append(lines,
		"",
		"🕒 <b>ᴛɪᴍє:</b> <code>"+EscapeHTML(FormatISTTime(ev.Timestamp))+"</code>",
	)

	var btnRow []gotgbot.InlineKeyboardButton
	if userID > 0 {
		btnRow = append(btnRow, CopyButton("Copy User ID", strconv.FormatInt(userID, 10), StylePrimary))
	}
	if cleanUser != "" {
		btnRow = append(btnRow, URLButton("User Profile", "https://t.me/"+cleanUser, StyleSuccess))
	}
	var mk gotgbot.InlineKeyboardMarkup
	if len(btnRow) > 0 {
		mk = gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{btnRow}}
	}

	bodyHTML := "<blockquote><p>" + strings.Join(lines, "<br/>") + "</p></blockquote>"
	heading := "✨ " + botName + " • sᴛᴧʀᴛ ʟσɢ"
	footer := botName + " • Private Start Logger"
	return RichCardWithButtons(heading, bodyHTML, footer, mk), mk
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
