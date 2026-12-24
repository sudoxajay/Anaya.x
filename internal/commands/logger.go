package commands

import (
	"context"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/keyboards"
)

// HandleMyChatMember logs when the bot is added to or removed from a group and clears
// any active voice chat playback on removal even when LeftChatMember is omitted in large groups.
func (d *Deps) HandleMyChatMember(b *gotgbot.Bot, ctx *ext.Context) error {
	if ctx == nil || ctx.MyChatMember == nil || d == nil {
		return nil
	}
	mcm := ctx.MyChatMember
	if !isGroupChatType(mcm.Chat.Type) {
		return ext.EndGroups
	}
	if mcm.OldChatMember == nil || mcm.NewChatMember == nil {
		return nil
	}
	if d.Cfg != nil {
		if botID := d.Cfg.BotID(); botID != 0 && mcm.NewChatMember.GetUser().Id != botID {
			return ext.EndGroups
		}
	}

	wasMember := isChatMemberPresent(mcm.OldChatMember)
	isMember := isChatMemberPresent(mcm.NewChatMember)
	if wasMember == isMember {
		return ext.EndGroups
	}

	if !isMember && d.Player != nil {
		d.Player.HandleCallEnded(context.Background(), mcm.Chat.Id)
	}

	var actor *gotgbot.User
	if mcm.From.Id != 0 {
		actorCopy := mcm.From
		actor = &actorCopy
	}
	ts := time.Now()
	if mcm.Date > 0 {
		ts = time.Unix(mcm.Date, 0)
	}

	d.sendGroupMembershipLog(b, keyboards.GroupMembershipLogEvent{
		Added:     isMember,
		Chat:      mcm.Chat,
		Actor:     actor,
		Timestamp: ts,
	})
	return ext.EndGroups
}

func (d *Deps) sendGroupMembershipLog(b *gotgbot.Bot, ev keyboards.GroupMembershipLogEvent) {
	if b == nil || d.Cfg == nil || d.Cfg.LogGroupID == 0 {
		return
	}
	rm, mk := keyboards.GroupMembershipLogRichCardFor(d.Cfg, ev)
	if _, err := keyboards.SendRich(b, d.Cfg.LogGroupID, rm, nil, 0, &mk); err != nil {
		d.logWarn("failed sending group membership log", "log_group_id", d.Cfg.LogGroupID, "chat_id", ev.Chat.Id, "added", ev.Added, "error", err)
	}
}

func (d *Deps) notifyStartLogger(b *gotgbot.Bot, user *gotgbot.User, startArg string) {
	if d == nil || b == nil || d.Cfg == nil || d.Cfg.LogGroupID == 0 || user == nil || user.Id <= 0 || user.IsBot {
		return
	}
	userCopy := *user
	go d.sendStartLog(b, &userCopy, startArg, time.Now())
}

func (d *Deps) sendStartLog(b *gotgbot.Bot, user *gotgbot.User, startArg string, ts time.Time) {
	if d == nil || b == nil || d.Cfg == nil || d.Cfg.LogGroupID == 0 || user == nil || user.Id <= 0 || user.IsBot {
		return
	}
	rm, mk := keyboards.StartLogRichCardFor(d.Cfg, keyboards.StartLogEvent{
		BotName:   d.Cfg.BotName(),
		User:      user,
		StartArg:  startArg,
		Timestamp: ts,
	})
	if _, err := keyboards.SendRich(b, d.Cfg.LogGroupID, rm, nil, 0, &mk); err != nil {
		d.logWarn("failed sending start log", "log_group_id", d.Cfg.LogGroupID, "user_id", user.Id, "error", err)
	}
}

func (d *Deps) logWarn(msg string, args ...any) {
	if d != nil && d.Logger != nil {
		d.Logger.Warn(msg, args...)
	}
}

func isGroupChatType(chatType string) bool {
	return chatType == "group" || chatType == "supergroup"
}

func isChatMemberPresent(cm gotgbot.ChatMember) bool {
	if cm == nil {
		return false
	}
	switch cm.GetStatus() {
	case "creator", "administrator", "member":
		return true
	case "restricted":
		return cm.MergeChatMember().IsMember
	default:
		return false
	}
}
