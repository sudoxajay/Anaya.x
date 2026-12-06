package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/keyboards"
)

var gptHTTPClient = &http.Client{Timeout: 30 * time.Second}

// GPT queries an OpenAI-compatible chat completion API (/gpt <prompt>),
// using SendRichMessageDraft (Bot API 10.1/10.2 <tg-thinking>) in private chats
// and sending the final output as a Rich Message card.
func (d *Deps) GPT(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	prompt := d.extractArgs(ctx)
	if prompt == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🤖 <b>Usage:</b> <code>/gpt &lt;your question&gt;</code>")
		return ext.EndGroups
	}
	if d.Cfg.OpenAIAPIKey == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "⚠️ Set <code>OPENAI_API_KEY</code> in <code>.env</code> to enable <code>/gpt</code>.")
		return ext.EndGroups
	}

	var waitMsg *gotgbot.Message
	if ctx.EffectiveChat.Type == "private" {
		_, _ = b.SendRichMessageDraft(ctx.EffectiveChat.Id, time.Now().UnixNano(), gotgbot.InputRichMessage{
			Html: "<tg-thinking>Thinking about your request...</tg-thinking>",
		}, nil)
	} else {
		waitMsg, _ = d.replyRichQuote(b, ctx.EffectiveMessage, "🤖 <i>Thinking...</i>")
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model": d.Cfg.OpenAIModel,
		"messages": []map[string]string{
			{"role": "system", "content": "You are " + d.Cfg.BotName() + ", a helpful Telegram music and chat assistant."},
			{"role": "user", "content": prompt},
		},
	})

	httpCtx, cancel := context.WithTimeout(bgCtx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(httpCtx, http.MethodPost, d.Cfg.OpenAIBaseURL+"/chat/completions", bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.Cfg.OpenAIAPIKey)

	resp, err := gptHTTPClient.Do(req)
	if err != nil {
		errBody := "<blockquote><p><code>" + keyboards.EscapeHTML(keyboards.SanitizeUserError(err)) + "</code></p></blockquote>"
		if waitMsg != nil {
			_ = d.editRichCard(b, waitMsg, "❌ GPT Error", errBody, d.Cfg.BotName())
		} else {
			_, _ = d.replyRichCard(b, ctx.EffectiveMessage, "❌ GPT Error", errBody, d.Cfg.BotName())
		}
		return ext.EndGroups
	}
	defer resp.Body.Close()

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(raw, &parsed)

	answer := ""
	if len(parsed.Choices) > 0 {
		answer = strings.TrimSpace(parsed.Choices[0].Message.Content)
	} else if parsed.Error != nil {
		answer = "Error: " + parsed.Error.Message
	} else {
		answer = "No response returned."
	}
	if len(answer) > 12000 {
		answer = answer[:12000] + "..."
	}

	body := fmt.Sprintf(
		"<blockquote expandable><p>%s</p></blockquote>",
		strings.ReplaceAll(keyboards.EscapeHTML(answer), "\n", "<br/>"),
	)
	footer := d.Cfg.BotName() + " • " + d.Cfg.OpenAIModel
	if waitMsg != nil {
		_ = d.editRichCard(b, waitMsg, "🤖 AI Answer", body, footer)
	} else {
		_, _ = d.replyRichCard(b, ctx.EffectiveMessage, "🤖 AI Answer", body, footer)
	}
	return ext.EndGroups
}

// StickerID returns the file_id and emoji of a replied sticker in a Rich Table.
func (d *Deps) StickerID(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	msg := ctx.EffectiveMessage
	if msg.ReplyToMessage == nil || msg.ReplyToMessage.Sticker == nil {
		_, _ = d.replyActionQuote(b, msg, "🧩 Reply to a sticker with <code>/stickerid</code>.")
		return ext.EndGroups
	}
	st := msg.ReplyToMessage.Sticker
	table := keyboards.RichCompactTableHTML(
		[]string{"Property", "Value"},
		[][]string{
			{"🆔 File ID", "<code>" + keyboards.EscapeHTML(st.FileId) + "</code>"},
			{"😀 Emoji", keyboards.EscapeHTML(st.Emoji)},
			{"📦 Pack", "<code>" + keyboards.EscapeHTML(st.SetName) + "</code>"},
		},
		"",
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				keyboards.CopyButton("Copy File ID", st.FileId, keyboards.StylePrimary),
				keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger),
			},
		},
	}
	_, _ = d.replyRichCardMarkup(b, msg, "🧩 Sticker Metadata", table, d.Cfg.BotName(), mk)
	return ext.EndGroups
}

// TagAll mentions group administrators cleanly and supports /cancel.
func (d *Deps) TagAll(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	if chat.Type == "private" {
		_, _ = d.replyRichQuote(b, ctx.EffectiveMessage, "⚠️ Group command only.")
		return ext.EndGroups
	}
	note := d.extractArgs(ctx)
	if note == "" {
		note = "Attention!"
	}

	admins, err := b.GetChatAdministrators(chat.Id, nil)
	if err != nil {
		_, _ = d.replyRichQuote(b, ctx.EffectiveMessage, "❌ "+keyboards.EscapeHTML(err.Error()))
		return ext.EndGroups
	}

	d.tagMu.Lock()
	if cancelOld, exists := d.tagJobs[chat.Id]; exists {
		cancelOld()
	}
	tagCtx, cancel := context.WithCancel(context.Background())
	d.tagJobs[chat.Id] = cancel
	d.tagMu.Unlock()

	go func() {
		defer cancel()
		defer func() {
			d.tagMu.Lock()
			delete(d.tagJobs, chat.Id)
			d.tagMu.Unlock()
		}()

		var mentions []string
		for _, m := range admins {
			u := m.GetUser()
			if u.IsBot {
				continue
			}
			mentions = append(mentions, keyboards.MentionHTML(u.Id, u.FirstName))
		}
		for i := 0; i < len(mentions); i += 5 {
			select {
			case <-tagCtx.Done():
				return
			default:
			}
			end := i + 5
			if end > len(mentions) {
				end = len(mentions)
			}
			rm := keyboards.RichCard("📣 "+note, "<blockquote><p>"+strings.Join(mentions[i:end], " • ")+"</p></blockquote>", d.Cfg.BotName())
			_, _ = keyboards.SendRich(b, chat.Id, rm, nil, 0, nil)
			if end < len(mentions) {
				select {
				case <-tagCtx.Done():
					return
				case <-time.After(1500 * time.Millisecond):
				}
			}
		}
	}()
	return ext.EndGroups
}

// CancelTagAll cancels any active tag job in the current chat.
func (d *Deps) CancelTagAll(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	d.tagMu.Lock()
	cancel, ok := d.tagJobs[ctx.EffectiveChat.Id]
	delete(d.tagJobs, ctx.EffectiveChat.Id)
	d.tagMu.Unlock()

	if ok && cancel != nil {
		cancel()
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🛑 Cancelled active tag-all.")
	} else {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "ℹ️ No active tag-all job in this chat.")
	}
	return ext.EndGroups
}

// Font stylizes input text into multiple Unicode fonts (/font <text>) with 1-tap Copy buttons inside the bubble.
func (d *Deps) Font(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	text := d.extractArgs(ctx)
	if text == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "🔤 <b>Usage:</b> <code>/font Anaya Music</code>")
		return ext.EndGroups
	}

	sc := keyboards.SmallCaps(text)
	mono := shiftASCII(text, 0x1D670, 0x1D68A)
	bold := shiftASCII(text, 0x1D400, 0x1D41A)
	bub := bubbleText(text)
	table := keyboards.RichCompactTableHTML(
		[]string{"Style", "Preview (Tap to Copy)"},
		[][]string{
			{"SmallCaps", "<code>" + keyboards.EscapeHTML(sc) + "</code>"},
			{"Monospace", "<code>" + keyboards.EscapeHTML(mono) + "</code>"},
			{"Bold Serif", "<code>" + keyboards.EscapeHTML(bold) + "</code>"},
			{"Bubble", "<code>" + keyboards.EscapeHTML(bub) + "</code>"},
		},
		"",
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				keyboards.CopyButton("SmallCaps", clampCopyText(sc), keyboards.StylePrimary),
				keyboards.CopyButton("Monospace", clampCopyText(mono), keyboards.StyleSuccess),
			},
			{
				keyboards.CopyButton("Bold Serif", clampCopyText(bold), keyboards.StylePrimary),
				keyboards.CopyButton("Bubble", clampCopyText(bub), keyboards.StyleSuccess),
			},
			{
				keyboards.CallbackButton("Commands", "help:page:3", keyboards.StylePrimary),
				keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger),
			},
		},
	}
	_, _ = d.replyRichCardMarkup(b, ctx.EffectiveMessage, "🔤 Stylized Fonts", table, d.Cfg.BotName(), mk)
	return ext.EndGroups
}

// Hashtag generates music & social hashtags for a topic (/hashtag <topic>) with a bubble Copy button.
func (d *Deps) Hashtag(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	topic := strings.TrimSpace(d.extractArgs(ctx))
	if topic == "" {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, "#️⃣ <b>Usage:</b> <code>/hashtag lofi</code>")
		return ext.EndGroups
	}
	clean := strings.ReplaceAll(strings.ToLower(topic), " ", "")
	botTag := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return -1
	}, d.Cfg.BotName())
	if botTag == "" {
		botTag = "music"
	}
	tags := []string{
		"#" + clean,
		"#" + clean + "music",
		"#" + clean + "vibes",
		"#musiclover",
		"#nowplaying",
		"#playlist",
		"#trending",
		"#" + botTag,
	}
	joined := strings.Join(tags, " ")
	body := "<pre><code>" + keyboards.EscapeHTML(joined) + "</code></pre>"
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				keyboards.CopyButton("Copy Hashtags", clampCopyText(joined), keyboards.StylePrimary),
				keyboards.CallbackButton("Close", "player:close", keyboards.StyleDanger),
			},
		},
	}
	_, _ = d.replyRichCardMarkup(b, ctx.EffectiveMessage, "#️⃣ Hashtags for "+topic, body, d.Cfg.BotName(), mk)
	return ext.EndGroups
}

func clampCopyText(s string) string {
	r := []rune(s)
	if len(r) > 64 {
		return string(r[:64])
	}
	return s
}

// Dice sends Telegram dice/dart/bowling/slot animations.
func (d *Deps) Dice(emoji string) func(b *gotgbot.Bot, ctx *ext.Context) error {
	return func(b *gotgbot.Bot, ctx *ext.Context) error {
		bgCtx := context.Background()
		if !d.enforce(bgCtx, b, ctx) {
			return ext.EndGroups
		}
		_, err := b.SendDice(ctx.EffectiveChat.Id, &gotgbot.SendDiceOpts{Emoji: emoji})
		return err
	}
}

// Coin flips a coin (/coin).
func (d *Deps) Coin(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	res := "🪙 <b>Heads!</b>"
	if rand.IntN(2) == 1 {
		res = "🪙 <b>Tails!</b>"
	}
	_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, res)
	return ext.EndGroups
}

// Action performs fun social interactions (/hug, /pat, /slap, /kiss).
func (d *Deps) Action(verb, emoji string) func(b *gotgbot.Bot, ctx *ext.Context) error {
	return func(b *gotgbot.Bot, ctx *ext.Context) error {
		bgCtx := context.Background()
		if !d.enforce(bgCtx, b, ctx) {
			return ext.EndGroups
		}
		msg := ctx.EffectiveMessage
		actor := keyboards.MentionHTML(ctx.EffectiveUser.Id, ctx.EffectiveUser.FirstName)
		target := "everyone"
		if msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
			u := msg.ReplyToMessage.From
			target = keyboards.MentionHTML(u.Id, u.FirstName)
		}
		_, _ = d.replyActionQuote(b, msg, fmt.Sprintf("%s %s %s %s!", emoji, actor, verb, target))
		return ext.EndGroups
	}
}

func shiftASCII(in string, upperBase, lowerBase rune) string {
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(upperBase + (r - 'A'))
		case r >= 'a' && r <= 'z':
			b.WriteRune(lowerBase + (r - 'a'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func bubbleText(in string) string {
	var b strings.Builder
	for _, r := range in {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteRune(0x24B6 + (r - 'A'))
		case r >= 'a' && r <= 'z':
			b.WriteRune(0x24D0 + (r - 'a'))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
