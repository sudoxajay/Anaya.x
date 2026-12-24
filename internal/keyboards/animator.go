package keyboards

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

const (
	defaultColorInterval = 6 * time.Second
	defaultColorTTL      = 60 * time.Second
	maxAnimatedPerChat   = 2
	maxAnimatedTotal     = 24
)

type animKey struct {
	chatID int64
	msgID  int64
}

// ColorAnimator safely cycles rich/inline button colors in-place every 3 seconds
// across multiple active command bubbles per chat while respecting Telegram 429 rate limits and bounded TTLs.
type ColorAnimator struct {
	mu           sync.Mutex
	interval     time.Duration
	ttl          time.Duration
	maxPerChat   int
	sessions     map[animKey]*animSession
	chatOrder    map[int64][]int64
	globalOrder  []animKey
	chatCooldown map[int64]time.Time
	seq          uint64
}

type animSession struct {
	key        animKey
	generation uint64
	cancel     context.CancelFunc
}

// DefaultAnimator drives live 3-second UI color cycling across active command bubbles.
var DefaultAnimator = NewColorAnimator(defaultColorInterval, defaultColorTTL)

// NewColorAnimator constructs a ColorAnimator with the given tick interval and max session TTL.
func NewColorAnimator(interval, ttl time.Duration) *ColorAnimator {
	if interval <= 0 {
		interval = defaultColorInterval
	}
	if ttl <= 0 {
		ttl = defaultColorTTL
	}
	return &ColorAnimator{
		interval:     interval,
		ttl:          ttl,
		maxPerChat:   maxAnimatedPerChat,
		sessions:     make(map[animKey]*animSession),
		chatOrder:    make(map[int64][]int64),
		chatCooldown: make(map[int64]time.Time),
	}
}

// StartColorAnimation is intentionally a no-op so sent cards keep static button colors
// without background editMessageText calls that downgrade custom <tg-emoji> icons in groups.
func StartColorAnimation(
	_ *gotgbot.Bot,
	_ *gotgbot.Message,
	_ gotgbot.InputRichMessage,
	_ gotgbot.InlineKeyboardMarkup,
	_ ...string,
) {
}

// StopColorAnimation cancels an active animation in chatID (all in chat if msgID == 0, or matching msgID).
func StopColorAnimation(chatID, msgID int64) {
	DefaultAnimator.Stop(chatID, msgID)
}

// StopAllColorAnimations cleanly cancels all running animation loops on bot shutdown.
func StopAllColorAnimations() {
	DefaultAnimator.StopAll()
}

// SendRichAnimated sends rm via SendRich and starts the 3-second color cycle if the message has buttons.
func SendRichAnimated(
	b *gotgbot.Bot,
	chatID int64,
	rm gotgbot.InputRichMessage,
	mediaRefs []string,
	replyToID int64,
	markup *gotgbot.InlineKeyboardMarkup,
) (*gotgbot.Message, error) {
	msg, err := SendRich(b, chatID, rm, mediaRefs, replyToID, markup)
	if err != nil || msg == nil {
		return msg, err
	}
	var mk gotgbot.InlineKeyboardMarkup
	if markup != nil {
		mk = *markup
	}
	StartColorAnimation(b, msg, rm, mk, mediaRefs...)
	return msg, nil
}

// EditRichAnimated edits msg via EditRichResult and keeps its 3-second color cycle running on the updated card.
func EditRichAnimated(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	mediaRefs ...string,
) error {
	edited, err := EditRichResult(b, msg, rm, markup, mediaRefs...)
	if err != nil || msg == nil {
		return err
	}
	target := edited
	if target == nil {
		target = &gotgbot.Message{
			MessageId: msg.GetMessageId(),
			Chat:      msg.GetChat(),
		}
	}
	StartColorAnimation(b, target, rm, markup, mediaRefs...)
	return nil
}

// Start begins (or updates) a per-message 3-second button color cycle, keeping up to 4 recent
// animated command messages running per chat so earlier /start or /help panels keep cycling too.
func (a *ColorAnimator) Start(
	b *gotgbot.Bot,
	msg *gotgbot.Message,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	mediaRefs ...string,
) {
	if a == nil || b == nil || msg == nil || msg.MessageId == 0 {
		return
	}
	if !ContainsRichButtons(rm.Html) && len(markup.InlineKeyboard) == 0 {
		return
	}

	// Re-bind any uploaded media to immutable Telegram file_ids so ticks never touch closed files/readers.
	// If media cannot be bound to a Telegram file_id, skip animating instead of stripping the image.
	stableRM, mediaOK := stabilizeAnimatedMedia(rm, msg, mediaRefs)
	if !mediaOK {
		return
	}
	if !ContainsRichButtons(stableRM.Html) && len(markup.InlineKeyboard) == 0 {
		return
	}

	chatID := msg.GetChat().Id
	if chatID == 0 {
		return
	}
	key := animKey{chatID: chatID, msgID: msg.MessageId}
	targetMsg := &gotgbot.Message{
		MessageId: msg.MessageId,
		Chat:      msg.GetChat(),
	}

	ctx, cancel := context.WithCancel(context.Background())

	a.mu.Lock()
	if prev := a.sessions[key]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	a.seq++
	gen := a.seq
	a.sessions[key] = &animSession{
		key:        key,
		generation: gen,
		cancel:     cancel,
	}
	a.trackOrderLocked(key)
	interval := a.interval
	ttl := a.ttl
	a.mu.Unlock()

	maxTicks := int(ttl / interval)
	if maxTicks < 1 {
		maxTicks = 1
	}

	go func() {
		defer a.clearIfMatch(key, gen, cancel)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		phase := 0
		for tick := 0; tick < maxTicks; tick++ {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}

			if wait := a.remainingCooldown(chatID); wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}

			phase = (phase + 1) % len(colorCycle)
			animMK := ApplyColorPhase(markup, phase)
			if !ContainsRichButtonRows(stableRM.Html) && len(animMK.InlineKeyboard) > 0 {
				if err := EditReplyMarkup(b, targetMsg, animMK); err != nil {
					if IsMessageGoneError(err) {
						return
					}
					if waitSec := RetryAfterSeconds(err); waitSec > 0 {
						a.setCooldown(chatID, time.Duration(waitSec+1)*time.Second)
						continue
					}
					if strings.Contains(strings.ToLower(err.Error()), "bad request") {
						slog.Debug("stopping color animation after markup edit error", "chat_id", chatID, "msg_id", targetMsg.MessageId, "error", err)
						return
					}
				}
				continue
			}

			animRM := stableRM
			if ContainsRichButtons(animRM.Html) {
				animRM.Html = CycleRichButtonsHTML(animRM.Html, phase)
			}

			edited, err := EditRichPreserveMedia(b, targetMsg, animRM, animMK, mediaRefs...)
			if err != nil {
				if IsMessageGoneError(err) {
					return
				}
				if waitSec := RetryAfterSeconds(err); waitSec > 0 {
					a.setCooldown(chatID, time.Duration(waitSec+1)*time.Second)
					continue
				}
				if len(stableRM.Media) > 0 || strings.Contains(strings.ToLower(err.Error()), "bad request") {
					slog.Debug("stopping color animation after edit error", "chat_id", chatID, "msg_id", targetMsg.MessageId, "error", err)
					return
				}
			} else if edited != nil && edited.RichMessage != nil && len(stableRM.Media) > 0 {
				if nextRM, ok := stabilizeAnimatedMedia(stableRM, edited, mediaRefs); ok {
					stableRM = nextRM
				} else {
					return
				}
			}
		}
	}()
}

// Stop stops the running animation loop for chatID (all in chat if msgID == 0, or matching msgID).
func (a *ColorAnimator) Stop(chatID, msgID int64) {
	if a == nil || chatID == 0 {
		return
	}
	a.mu.Lock()
	if msgID == 0 {
		for _, id := range a.chatOrder[chatID] {
			a.cancelAndDeleteLocked(animKey{chatID: chatID, msgID: id})
		}
		delete(a.chatOrder, chatID)
	} else {
		a.cancelAndDeleteLocked(animKey{chatID: chatID, msgID: msgID})
	}
	a.mu.Unlock()
}

// StopAll stops every active color animation across all chats.
func (a *ColorAnimator) StopAll() {
	if a == nil {
		return
	}
	a.mu.Lock()
	for k, sess := range a.sessions {
		delete(a.sessions, k)
		if sess != nil && sess.cancel != nil {
			sess.cancel()
		}
	}
	a.chatOrder = make(map[int64][]int64)
	a.globalOrder = nil
	a.mu.Unlock()
}

func (a *ColorAnimator) trackOrderLocked(key animKey) {
	ids := a.chatOrder[key.chatID]
	filtered := make([]int64, 0, len(ids)+1)
	for _, id := range ids {
		if id != key.msgID {
			filtered = append(filtered, id)
		}
	}
	filtered = append(filtered, key.msgID)
	for len(filtered) > a.maxPerChat {
		evictID := filtered[0]
		filtered = filtered[1:]
		a.cancelAndDeleteLocked(animKey{chatID: key.chatID, msgID: evictID})
	}
	a.chatOrder[key.chatID] = filtered

	gFiltered := make([]animKey, 0, len(a.globalOrder)+1)
	for _, k := range a.globalOrder {
		if k != key {
			gFiltered = append(gFiltered, k)
		}
	}
	gFiltered = append(gFiltered, key)
	for len(gFiltered) > maxAnimatedTotal {
		evictKey := gFiltered[0]
		gFiltered = gFiltered[1:]
		a.cancelAndDeleteLocked(evictKey)
	}
	a.globalOrder = gFiltered
}

func (a *ColorAnimator) cancelAndDeleteLocked(key animKey) {
	if sess := a.sessions[key]; sess != nil {
		delete(a.sessions, key)
		if sess.cancel != nil {
			sess.cancel()
		}
	}
}

func (a *ColorAnimator) clearIfMatch(key animKey, gen uint64, cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	}
	a.mu.Lock()
	if sess := a.sessions[key]; sess != nil && sess.generation == gen {
		delete(a.sessions, key)
	}
	a.mu.Unlock()
}

func (a *ColorAnimator) remainingCooldown(chatID int64) time.Duration {
	a.mu.Lock()
	until := a.chatCooldown[chatID]
	a.mu.Unlock()
	if until.IsZero() {
		return 0
	}
	if d := time.Until(until); d > 0 {
		return d
	}
	return 0
}

func (a *ColorAnimator) setCooldown(chatID int64, d time.Duration) {
	a.mu.Lock()
	if len(a.chatCooldown) > 100 {
		a.chatCooldown = make(map[int64]time.Time)
	}
	target := time.Now().Add(d)
	if existing := a.chatCooldown[chatID]; target.After(existing) {
		a.chatCooldown[chatID] = target
	}
	a.mu.Unlock()
}

func mediaKindAndExistingFileID(media any) (bool, string) {
	switch v := media.(type) {
	case gotgbot.InputMediaVideo:
		return true, inputFileByIDValue(v.Media)
	case *gotgbot.InputMediaVideo:
		if v != nil {
			return true, inputFileByIDValue(v.Media)
		}
		return true, ""
	case gotgbot.InputMediaAnimation:
		if id := inputFileByIDValue(v.Media); id != "" {
			return true, PlayerVideoFileID(id, true)
		}
		return true, ""
	case *gotgbot.InputMediaAnimation:
		if v != nil {
			if id := inputFileByIDValue(v.Media); id != "" {
				return true, PlayerVideoFileID(id, true)
			}
		}
		return true, ""
	case gotgbot.InputMediaPhoto:
		return false, inputFileByIDValue(v.Media)
	case *gotgbot.InputMediaPhoto:
		if v != nil {
			return false, inputFileByIDValue(v.Media)
		}
	}
	return false, ""
}

func stabilizeAnimatedMedia(rm gotgbot.InputRichMessage, msg *gotgbot.Message, refs []string) (gotgbot.InputRichMessage, bool) {
	if len(rm.Media) == 0 {
		return rm, true
	}
	photoIDs := ExtractPhotoFileIDs(msg)
	videoIDs := ExtractVideoFileIDs(msg)
	pi, vi := 0, 0
	outMedias := make([]gotgbot.InputRichMessageMedia, 0, len(rm.Media))
	for i, m := range rm.Media {
		isVid, existingID := mediaKindAndExistingFileID(m.Media)
		if isVid {
			fid := ""
			if vi < len(videoIDs) && videoIDs[vi] != "" {
				fid = videoIDs[vi]
			} else if existingID != "" {
				fid = existingID
			}
			vi++
			if fid != "" {
				if wrapped, ok := OpenRichVideoByFileID(m.Id, fid); ok {
					outMedias = append(outMedias, wrapped)
				}
			}
			continue
		}

		fid := ""
		if pi < len(photoIDs) && photoIDs[pi] != "" {
			fid = photoIDs[pi]
		} else if i < len(refs) && refs[i] != "" {
			if cached, ok := CachedFileID(refs[i]); ok {
				fid = cached
			}
		} else if existingID != "" {
			fid = existingID
		}
		pi++
		if fid != "" {
			if wrapped, ok := OpenRichPhotoByFileID(m.Id, fid); ok {
				outMedias = append(outMedias, wrapped)
			}
		}
	}

	cloned := rm
	if len(outMedias) == len(rm.Media) {
		cloned.Media = outMedias
		return cloned, true
	}
	// Do not strip media during background color ticks; stop animation instead.
	return rm, false
}
