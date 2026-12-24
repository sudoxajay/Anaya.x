package commands

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/keyboards"
)

// Auth authorizes a user to control music playback in the current chat.
func (d *Deps) Auth(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if ctx.EffectiveChat.Type == "private" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "warn")+" Use this command inside a group.")
		return ext.EndGroups
	}
	isAdm, err := d.Guard.IsChatAdmin(b, ctx.EffectiveChat.Id, ctx.EffectiveUser.Id)
	if (err != nil || !isAdm) && !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "shield")+" Group Admin permission required.")
		return ext.EndGroups
	}

	targetID, targetName := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply to a user or pass <code>/auth &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.AddAuthUser(bgCtx, ctx.EffectiveChat.Id, targetID, ctx.EffectiveUser.Id); err != nil {
		_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "error", "Error", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	d.Guard.InvalidateChat(ctx.EffectiveChat.Id)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Authorized %s (<code>%d</code>) for playback controls.", keyboards.IconHTML(d.Cfg, "key"), keyboards.MentionHTML(targetID, targetName), targetID))
	return ext.EndGroups
}

// UnAuth removes a user's playback authorization in the current chat.
func (d *Deps) UnAuth(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	isAdm, err := d.Guard.IsChatAdmin(b, ctx.EffectiveChat.Id, ctx.EffectiveUser.Id)
	if (err != nil || !isAdm) && !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "shield")+" Group Admin permission required.")
		return ext.EndGroups
	}

	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply to a user or pass <code>/unauth &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.RemoveAuthUser(bgCtx, ctx.EffectiveChat.Id, targetID); err != nil {
		_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "error", "Error", "<blockquote><p><code>"+keyboards.EscapeHTML(err.Error())+"</code></p></blockquote>", d.Cfg.BotName())
		return ext.EndGroups
	}
	d.Guard.InvalidateChat(ctx.EffectiveChat.Id)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Removed auth for <code>%d</code>.", keyboards.IconHTML(d.Cfg, "trash"), targetID))
	return ext.EndGroups
}

// AuthUsers lists authorized user IDs for the current chat as a Rich List.
func (d *Deps) AuthUsers(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	ids, err := d.DB.ListAuthUsers(bgCtx, ctx.EffectiveChat.Id)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	if len(ids) == 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "key")+" No authorized users added in this chat.")
		return ext.EndGroups
	}
	var sb strings.Builder
	sb.WriteString("<ul>\n")
	for _, id := range ids {
		sb.WriteString(fmt.Sprintf("<li><p><code>%d</code></p></li>\n", id))
	}
	sb.WriteString("</ul>")
	_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "key", "Authorized Users", sb.String(), d.Cfg.BotName())
	return ext.EndGroups
}

// PlayMode configures who can invoke /play in the group ("everyone" or "admins").
func (d *Deps) PlayMode(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	isAdm, err := d.Guard.IsChatAdmin(b, ctx.EffectiveChat.Id, ctx.EffectiveUser.Id)
	if (err != nil || !isAdm) && !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "shield")+" Group Admin permission required.")
		return ext.EndGroups
	}
	arg := strings.ToLower(strings.TrimSpace(d.extractArgs(ctx)))
	if arg != "everyone" && arg != "admins" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: <code>/playmode everyone</code> or <code>/playmode admins</code>")
		return ext.EndGroups
	}
	if err := d.DB.UpdateChatPlayMode(bgCtx, ctx.EffectiveChat.Id, arg); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Play mode set to <b>%s</b>.", keyboards.IconHTML(d.Cfg, "settings"), strings.ToUpper(arg)))
	return ext.EndGroups
}

// Reload confirms live admin & MongoDB cache synchronization.
func (d *Deps) Reload(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	admins, err := b.GetChatAdministrators(ctx.EffectiveChat.Id, nil)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" Failed reloading admins: <code>"+keyboards.EscapeHTML(err.Error())+"</code>")
		return ext.EndGroups
	}
	d.Guard.InvalidateChat(ctx.EffectiveChat.Id)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Reloaded <b>%d</b> chat admins successfully.", keyboards.IconHTML(d.Cfg, "reload"), len(admins)))
	return ext.EndGroups
}

// ChannelPlay links a channel ID to the current group for /cplay.
func (d *Deps) ChannelPlay(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	arg := strings.TrimSpace(d.extractArgs(ctx))
	if strings.EqualFold(arg, "disable") || strings.EqualFold(arg, "off") {
		if err := d.DB.SetCPlayChannel(bgCtx, ctx.EffectiveChat.Id, 0); err != nil {
			_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
			return ext.EndGroups
		}
		d.Player.SetCPlayChannel(bgCtx, ctx.EffectiveChat.Id, 0)
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "broadcast")+" Channel Play disabled for this group.")
		return ext.EndGroups
	}
	chID, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || chID >= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: <code>/channelplay -1001234567890</code> or <code>/channelplay disable</code>")
		return ext.EndGroups
	}
	if err := d.DB.SetCPlayChannel(bgCtx, ctx.EffectiveChat.Id, chID); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Player.SetCPlayChannel(bgCtx, ctx.EffectiveChat.Id, chID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Linked channel <code>%d</code> for <code>/cplay</code>.", keyboards.IconHTML(d.Cfg, "broadcast"), chID))
	return ext.EndGroups
}

type broadcastOptions struct {
	IncludeUsers bool
	Pin          bool
	Text         string
	Markup       *gotgbot.InlineKeyboardMarkup
}

// parseBroadcastArgs parses -user, -pin, repeatable -btn "Label | URL [&& Label2 | URL2]" flags,
// and remaining announcement text cleanly while preserving newlines in multi-line broadcasts.
func parseBroadcastArgs(raw string) (broadcastOptions, error) {
	var opts broadcastOptions
	var textBuf strings.Builder
	var rows [][]gotgbot.InlineKeyboardButton

	s := strings.TrimSpace(raw)
	for len(s) > 0 {
		trimmed := strings.TrimLeftFunc(s, unicode.IsSpace)
		leadingWS := s[:len(s)-len(trimmed)]
		s = trimmed
		if len(s) == 0 {
			break
		}

		if _, rem, ok := matchBroadcastFlag(s, "-user"); ok {
			opts.IncludeUsers = true
			s = rem
			continue
		}
		if _, rem, ok := matchBroadcastFlag(s, "-pin"); ok {
			opts.Pin = true
			s = rem
			continue
		}
		if _, rem, ok := matchBroadcastFlag(s, "-btn"); ok {
			spec, nextRem, err := readBtnSpec(rem)
			if err != nil {
				return opts, err
			}
			row, err := parseBroadcastButtonRow(spec)
			if err != nil {
				return opts, err
			}
			rows = append(rows, row)
			s = nextRem
			continue
		}
		if _, rem, ok := matchBroadcastFlag(s, "-button"); ok {
			spec, nextRem, err := readBtnSpec(rem)
			if err != nil {
				return opts, err
			}
			row, err := parseBroadcastButtonRow(spec)
			if err != nil {
				return opts, err
			}
			rows = append(rows, row)
			s = nextRem
			continue
		}

		if textBuf.Len() > 0 && leadingWS != "" {
			textBuf.WriteString(leadingWS)
		}
		end := strings.IndexFunc(s, unicode.IsSpace)
		if end < 0 {
			textBuf.WriteString(s)
			break
		}
		textBuf.WriteString(s[:end])
		s = s[end:]
	}

	opts.Text = strings.TrimSpace(textBuf.String())
	if len(rows) > 0 {
		mk := gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
		opts.Markup = &mk
	}
	return opts, nil
}

func matchBroadcastFlag(s, flag string) (string, string, bool) {
	if len(s) < len(flag) || !strings.EqualFold(s[:len(flag)], flag) {
		return "", s, false
	}
	if len(s) == len(flag) || unicode.IsSpace(rune(s[len(flag)])) {
		return flag, s[len(flag):], true
	}
	return "", s, false
}

func readBtnSpec(raw string) (string, string, error) {
	s := strings.TrimLeftFunc(raw, unicode.IsSpace)
	if s == "" {
		return "", "", fmt.Errorf(`missing button after -btn; example: <code>-btn "Updates | https://t.me/AnayaUpdates"</code>`)
	}
	if s[0] == '"' || s[0] == '\'' {
		quote := s[0]
		end := strings.IndexByte(s[1:], quote)
		if end < 0 {
			return "", "", fmt.Errorf(`unclosed quote in -btn; example: <code>-btn "Updates | https://t.me/AnayaUpdates"</code>`)
		}
		return strings.TrimSpace(s[1 : 1+end]), s[2+end:], nil
	}

	// Unquoted form: scan `<Label> | <URL> [| <style>] [&& <Label2> | <URL2> ...]` cleanly.
	var spec strings.Builder
	cur := s
	for {
		pipeIdx := strings.IndexByte(cur, '|')
		if pipeIdx <= 0 {
			return "", "", fmt.Errorf(`invalid -btn syntax; expected <code>Label | https://...</code>`)
		}
		labelPart := cur[:pipeIdx]
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(labelPart)), "-") {
			return "", "", fmt.Errorf(`invalid -btn syntax; expected <code>Label | https://...</code>`)
		}
		spec.WriteString(labelPart)
		spec.WriteByte('|')

		afterPipe := strings.TrimLeftFunc(cur[pipeIdx+1:], unicode.IsSpace)
		if afterPipe == "" {
			return "", "", fmt.Errorf(`missing URL after | in -btn`)
		}
		urlEnd := strings.IndexFunc(afterPipe, unicode.IsSpace)
		if urlEnd < 0 {
			spec.WriteString(afterPipe)
			cur = ""
			break
		}
		spec.WriteString(afterPipe[:urlEnd])
		cur = strings.TrimLeftFunc(afterPipe[urlEnd:], unicode.IsSpace)

		// Optional spaced `| style` token on same button.
		if strings.HasPrefix(cur, "|") {
			afterStylePipe := strings.TrimLeftFunc(cur[1:], unicode.IsSpace)
			stEnd := strings.IndexFunc(afterStylePipe, unicode.IsSpace)
			spec.WriteByte('|')
			if stEnd < 0 {
				spec.WriteString(afterStylePipe)
				cur = ""
				break
			}
			spec.WriteString(afterStylePipe[:stEnd])
			cur = strings.TrimLeftFunc(afterStylePipe[stEnd:], unicode.IsSpace)
		}

		// Optional `&&` to add another button side-by-side on the same row.
		if strings.HasPrefix(cur, "&&") {
			spec.WriteString(" && ")
			cur = strings.TrimLeftFunc(cur[2:], unicode.IsSpace)
			continue
		}
		break
	}
	return strings.TrimSpace(spec.String()), cur, nil
}

func parseBroadcastButtonRow(spec string) ([]gotgbot.InlineKeyboardButton, error) {
	items := strings.Split(spec, "&&")
	row := make([]gotgbot.InlineKeyboardButton, 0, len(items))
	for _, rawItem := range items {
		item := strings.TrimSpace(rawItem)
		if item == "" {
			continue
		}
		parts := strings.Split(item, "|")
		if len(parts) < 2 || len(parts) > 3 {
			return nil, fmt.Errorf(`invalid -btn item %q; use <code>Label | https://...</code>`, keyboards.EscapeHTML(item))
		}
		label := strings.TrimSpace(parts[0])
		rawURL := strings.TrimSpace(parts[1])
		if label == "" {
			return nil, fmt.Errorf(`button label cannot be empty in %q`, keyboards.EscapeHTML(item))
		}
		normURL, ok := normalizeBroadcastURL(rawURL)
		if !ok {
			return nil, fmt.Errorf(`invalid button URL %q (use https://..., t.me/..., or @username)`, keyboards.EscapeHTML(rawURL))
		}
		style := keyboards.StylePrimary
		if len(parts) == 3 {
			style = parseBroadcastButtonStyle(parts[2])
		}
		row = append(row, keyboards.URLButton(label, normURL, style))
	}
	if len(row) == 0 {
		return nil, fmt.Errorf(`empty -btn row`)
	}
	return row, nil
}

func normalizeBroadcastURL(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false
	}
	if strings.HasPrefix(v, "@") && len(v) > 1 && !strings.ContainsAny(v, " /?") {
		v = "https://t.me/" + strings.TrimPrefix(v, "@")
	} else if strings.HasPrefix(strings.ToLower(v), "t.me/") || strings.HasPrefix(strings.ToLower(v), "telegram.me/") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "https" && scheme != "http") || u.Host == "" {
		return "", false
	}
	return v, true
}

func parseBroadcastButtonStyle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "green", "success":
		return keyboards.StyleSuccess
	case "red", "danger":
		return keyboards.StyleDanger
	case "plain", "default", "none":
		return ""
	default:
		return keyboards.StylePrimary
	}
}

func (d *Deps) resolveBroadcastMarkup(opts broadcastOptions, replyMsg *gotgbot.Message) *gotgbot.InlineKeyboardMarkup {
	var base gotgbot.InlineKeyboardMarkup
	switch {
	case opts.Markup != nil && len(opts.Markup.InlineKeyboard) > 0:
		base = *opts.Markup
	case replyMsg != nil && replyMsg.ReplyMarkup != nil && len(replyMsg.ReplyMarkup.InlineKeyboard) > 0:
		base = *replyMsg.ReplyMarkup
	default:
		return nil
	}
	sanitized := keyboards.SanitizeGuestMarkup(d.Cfg, base)
	if len(sanitized.InlineKeyboard) == 0 {
		return nil
	}
	return &sanitized
}

func (d *Deps) sendBroadcastItem(
	b *gotgbot.Bot,
	srcChatID, targetID int64,
	isGroup bool,
	replyMsg *gotgbot.Message,
	cleanText string,
	markup *gotgbot.InlineKeyboardMarkup,
	pin bool,
) bool {
	if replyMsg != nil {
		var copyOpts *gotgbot.CopyMessageOpts
		if markup != nil && len(markup.InlineKeyboard) > 0 {
			copyOpts = &gotgbot.CopyMessageOpts{ReplyMarkup: *markup}
		}
		copied, cpErr := b.CopyMessage(targetID, srcChatID, replyMsg.MessageId, copyOpts)
		if cpErr != nil && markup != nil && isMarkupCopyFallbackErr(cpErr) {
			plainMK := keyboards.StripButtonStyles(*markup)
			if len(plainMK.InlineKeyboard) > 0 {
				copied, cpErr = b.CopyMessage(targetID, srcChatID, replyMsg.MessageId, &gotgbot.CopyMessageOpts{ReplyMarkup: plainMK})
			}
			if cpErr != nil {
				copied, cpErr = b.CopyMessage(targetID, srcChatID, replyMsg.MessageId, nil)
			}
		}
		if cpErr != nil {
			return false
		}
		if pin && isGroup && copied != nil {
			_, _ = b.PinChatMessage(targetID, copied.MessageId, &gotgbot.PinChatMessageOpts{DisableNotification: true})
		}
		return true
	}

	return d.sendBroadcastText(b, targetID, cleanText, markup, pin && isGroup)
}

func (d *Deps) sendBroadcastText(
	b *gotgbot.Bot,
	targetID int64,
	cleanText string,
	markup *gotgbot.InlineKeyboardMarkup,
	pin bool,
) bool {
	var sendOpts *gotgbot.SendMessageOpts
	hasMK := markup != nil && len(markup.InlineKeyboard) > 0
	if hasMK {
		sendOpts = &gotgbot.SendMessageOpts{ReplyMarkup: *markup}
	}
	sent, sErr := b.SendMessage(targetID, cleanText, sendOpts)
	if sErr != nil && hasMK {
		curMK := *markup
		if keyboards.ShouldFallbackCustomEmoji(sErr, "") {
			curMK = keyboards.StripButtonCustomEmojiIDs(curMK)
			sent, sErr = b.SendMessage(targetID, cleanText, &gotgbot.SendMessageOpts{ReplyMarkup: curMK})
		}
		if sErr != nil && isMarkupCopyFallbackErr(sErr) {
			plainMK := keyboards.StripButtonStyles(curMK)
			if len(plainMK.InlineKeyboard) > 0 {
				sent, sErr = b.SendMessage(targetID, cleanText, &gotgbot.SendMessageOpts{ReplyMarkup: plainMK})
			}
			if sErr != nil {
				sent, sErr = b.SendMessage(targetID, cleanText, nil)
			}
		}
	}
	if sErr != nil {
		return false
	}
	if pin && sent != nil {
		_, _ = b.PinChatMessage(targetID, sent.MessageId, &gotgbot.PinChatMessageOpts{DisableNotification: true})
	}
	return true
}

func isMarkupCopyFallbackErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "button_") || strings.Contains(low, "reply_markup") || strings.Contains(low, "style")
}

// GCast broadcasts a replied message (preserving or overriding inline buttons) or text to tracked chats and optionally users.
func (d *Deps) GCast(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	if !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "ban")+" Sudo permission required.")
		return ext.EndGroups
	}

	msg := ctx.EffectiveMessage
	parsed, parseErr := parseBroadcastArgs(d.extractArgs(ctx))
	if parseErr != nil {
		_, _ = d.replyActionQuote(b, msg, keyboards.IconHTML(d.Cfg, "error")+" "+parseErr.Error())
		return ext.EndGroups
	}

	if msg.ReplyToMessage == nil && parsed.Text == "" {
		_, _ = d.replyActionQuote(b, msg, "Usage: reply to a message or pass text with <code>/broadcast [-user] [-pin] [-btn \"Label | https://...\"]</code> (use <code>&amp;&amp;</code> for side-by-side buttons).")
		return ext.EndGroups
	}
	if d.DB == nil {
		_, _ = d.replyActionQuote(b, msg, keyboards.IconHTML(d.Cfg, "error")+" Database is disabled; cannot list broadcast targets.")
		return ext.EndGroups
	}

	chats, err := d.DB.ListAllChatIDs(bgCtx)
	if err != nil {
		_, _ = d.replyActionQuote(b, msg, keyboards.IconHTML(d.Cfg, "error")+" Failed listing chats: <code>"+keyboards.EscapeHTML(err.Error())+"</code>")
		return ext.EndGroups
	}
	var users []int64
	if parsed.IncludeUsers {
		users, _ = d.DB.ListAllUserIDs(bgCtx)
	}

	markup := d.resolveBroadcastMarkup(parsed, msg.ReplyToMessage)
	status, _ := d.replyRichQuote(b, msg, fmt.Sprintf("%s Broadcasting to <b>%d</b> chats &amp; <b>%d</b> users...", keyboards.IconHTML(d.Cfg, "broadcast"), len(chats), len(users)))

	go func() {
		sentChats, sentUsers, failed := 0, 0, 0
		for _, cid := range chats {
			if d.sendBroadcastItem(b, msg.Chat.Id, cid, true, msg.ReplyToMessage, parsed.Text, markup, parsed.Pin) {
				sentChats++
			} else {
				failed++
			}
			time.Sleep(50 * time.Millisecond)
		}
		for _, uid := range users {
			if d.sendBroadcastItem(b, msg.Chat.Id, uid, false, msg.ReplyToMessage, parsed.Text, markup, parsed.Pin) {
				sentUsers++
			} else {
				failed++
			}
			time.Sleep(50 * time.Millisecond)
		}

		if status != nil {
			table := keyboards.RichTableHTML(
				[]string{"Target", "Delivered"},
				[][]string{
					{keyboards.IconHTML(d.Cfg, "chat") + " Chats", fmt.Sprintf("<code>%d</code>", sentChats)},
					{keyboards.IconHTML(d.Cfg, "user") + " Users", fmt.Sprintf("<code>%d</code>", sentUsers)},
					{keyboards.IconHTML(d.Cfg, "warn") + " Failed", fmt.Sprintf("<code>%d</code>", failed)},
				},
				"",
			)
			_ = d.editRichCardIcon(b, status, "ok", "Broadcast Finished", table, d.Cfg.BotName())
		}
	}()
	return ext.EndGroups
}

// BLChat blacklists a chat ID (or current chat).
func (d *Deps) BLChat(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	fields := strings.Fields(d.extractArgs(ctx))
	targetID := ctx.EffectiveChat.Id
	reason := ""
	if len(fields) > 0 {
		if id, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			targetID = id
			if len(fields) > 1 {
				reason = strings.Join(fields[1:], " ")
			}
		} else {
			reason = strings.Join(fields, " ")
		}
	}
	if err := d.DB.BlacklistChat(bgCtx, targetID, ctx.EffectiveUser.Id, reason); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Blacklisted chat <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ban"), targetID))
	return ext.EndGroups
}

// UnBLChat removes a chat from the blacklist.
func (d *Deps) UnBLChat(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID := ctx.EffectiveChat.Id
	if arg := strings.TrimSpace(d.extractArgs(ctx)); arg != "" {
		if id, err := strconv.ParseInt(arg, 10, 64); err == nil {
			targetID = id
		}
	}
	if err := d.DB.UnblacklistChat(bgCtx, targetID); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateChat(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Unblacklisted chat <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ok"), targetID))
	return ext.EndGroups
}

// BLChats lists blacklisted chats as a Rich List.
func (d *Deps) BLChats(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	rows, err := d.DB.ListBlacklistedChats(bgCtx)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	if len(rows) == 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "ok")+" No blacklisted chats.")
		return ext.EndGroups
	}
	var sb strings.Builder
	sb.WriteString("<ul>\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("<li><p><code>%d</code> %s</p></li>\n", r.ChatID, keyboards.EscapeHTML(r.Reason)))
	}
	sb.WriteString("</ul>")
	_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "ban", "Blacklisted Chats", sb.String(), d.Cfg.BotName())
	return ext.EndGroups
}

// BlockUser blacklists a user locally.
func (d *Deps) BlockUser(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply or pass <code>/block &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.BlacklistUser(bgCtx, targetID, ctx.EffectiveUser.Id, ""); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Blocked user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ban"), targetID))
	return ext.EndGroups
}

// UnblockUser unblocks a locally blacklisted user.
func (d *Deps) UnblockUser(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply or pass <code>/unblock &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.UnblacklistUser(bgCtx, targetID); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Unblocked user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ok"), targetID))
	return ext.EndGroups
}

// BlockedUsers lists locally blocked users as a Rich List.
func (d *Deps) BlockedUsers(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	rows, err := d.DB.ListBlacklistedUsers(bgCtx)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	if len(rows) == 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "ok")+" No blocked users.")
		return ext.EndGroups
	}
	var sb strings.Builder
	sb.WriteString("<ul>\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("<li><p><code>%d</code></p></li>\n", r.UserID))
	}
	sb.WriteString("</ul>")
	_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "ban", "Blocked Users", sb.String(), d.Cfg.BotName())
	return ext.EndGroups
}

// GBan globally bans a user.
func (d *Deps) GBan(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	arg := d.extractArgs(ctx)
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, arg)
	if targetID <= 0 || d.Guard.IsSudo(bgCtx, targetID) {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "warn")+" Specify a valid non-sudo user ID or reply to them.")
		return ext.EndGroups
	}
	if err := d.DB.GBanUser(bgCtx, targetID, ctx.EffectiveUser.Id, arg); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Globally banned user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ban"), targetID))
	return ext.EndGroups
}

// UnGBan lifts a global ban.
func (d *Deps) UnGBan(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply or pass <code>/ungban &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.UnGBanUser(bgCtx, targetID); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Globally unbanned user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "ok"), targetID))
	return ext.EndGroups
}

// GBanned lists all globally banned users as a Rich List.
func (d *Deps) GBanned(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsSudo(bgCtx, ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	rows, err := d.DB.ListGBannedUsers(bgCtx)
	if err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	if len(rows) == 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "ok")+" No globally banned users.")
		return ext.EndGroups
	}
	var sb strings.Builder
	sb.WriteString("<ul>\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("<li><p><code>%d</code></p></li>\n", r.UserID))
	}
	sb.WriteString("</ul>")
	_, _ = d.replyRichCardIcon(b, ctx.EffectiveMessage, "ban", "Globally Banned Users", sb.String(), d.Cfg.BotName())
	return ext.EndGroups
}

// AddSudo promotes a user to dynamic sudo (owner only).
func (d *Deps) AddSudo(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsOwner(ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply or pass <code>/addsudo &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.AddSudo(bgCtx, targetID, ctx.EffectiveUser.Id); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Added sudo user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "crown"), targetID))
	return ext.EndGroups
}

// DelSudo revokes dynamic sudo (owner only).
func (d *Deps) DelSudo(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.Guard.IsOwner(ctx.EffectiveUser.Id) {
		return ext.EndGroups
	}
	targetID, _ := d.resolveTargetUserID(ctx.EffectiveMessage, d.extractArgs(ctx))
	if targetID <= 0 {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "Usage: reply or pass <code>/delsudo &lt;user_id&gt;</code>")
		return ext.EndGroups
	}
	if err := d.DB.RemoveSudo(bgCtx, targetID); err != nil {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}
	d.Guard.InvalidateUser(targetID)
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, fmt.Sprintf("%s Removed sudo user <code>%d</code>.", keyboards.IconHTML(d.Cfg, "trash"), targetID))
	return ext.EndGroups
}
