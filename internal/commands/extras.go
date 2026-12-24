package commands

import (
	"context"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/keyboards"
)

// TagAll mentions group administrators cleanly and supports /cancel.
func (d *Deps) TagAll(b *gotgbot.Bot, ctx *ext.Context) error {
	bgCtx := context.Background()
	if !d.enforce(bgCtx, b, ctx) || !d.requireControlPermission(bgCtx, b, ctx) {
		return ext.EndGroups
	}
	chat := ctx.EffectiveChat
	if chat.Type == "private" {
		_, _ = d.replyRichQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "warn")+" Group command only.")
		return ext.EndGroups
	}
	note := strings.TrimSpace(d.extractArgs(ctx))

	admins, err := b.GetChatAdministrators(chat.Id, nil)
	if err != nil {
		_, _ = d.replyRichQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "error")+" "+keyboards.EscapeHTML(err.Error()))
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
			text := formatTagBatchHTML(note, mentions[i:end])
			_, _ = b.SendMessage(chat.Id, text, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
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

func formatTagBatchHTML(note string, batch []string) string {
	mentionLine := strings.Join(batch, " • ")
	note = strings.TrimSpace(note)
	if note == "" {
		return mentionLine
	}
	return keyboards.EscapeHTML(note) + "\n\n" + mentionLine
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
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "stop")+" Cancelled active tag-all.")
	} else {
		_, _ = d.replyActionQuote(b, ctx.EffectiveMessage, keyboards.IconHTML(d.Cfg, "warn")+" No active tag-all job in this chat.")
	}
	return ext.EndGroups
}
