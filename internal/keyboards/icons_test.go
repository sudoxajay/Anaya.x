package keyboards

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/music"
)

func TestPremiumEmojiConfigAndRendering(t *testing.T) {
	emojiPath := filepath.Join(t.TempDir(), "emojis.json")
	cfg := &config.Config{
		OwnerID:             123456,
		SupportURL:          "https://t.me/AnayaSupport",
		UpdatesURL:          "https://t.me/AnayaUpdates",
		StartMedia:          filepath.Join("..", "..", "assets", "welcome.png"),
		PremiumEmojiEnabled: false,
		EmojiConfigPath:     emojiPath,
	}
	cfg.SetBotIdentity(1, "ANAYA MUSIC", "AnayaMusicBot")

	if err := InitIcons(cfg); err != nil {
		t.Fatalf("InitIcons failed: %v", err)
	}
	t.Cleanup(func() {
		_ = InitIcons(nil)
	})

	if _, err := SetSlotCustomEmoji(emojiPath, "bolt", "5368324170671202286", "⚡"); err != nil {
		t.Fatalf("SetSlotCustomEmoji bolt failed: %v", err)
	}
	if _, err := SetSlotCustomEmoji(emojiPath, "btn_updates", "5368324170671202287", "📢"); err != nil {
		t.Fatalf("SetSlotCustomEmoji btn_updates failed: %v", err)
	}
	if _, err := SetSlotCustomEmoji(emojiPath, "btn_play", "5368324170671202288", "▶️"); err != nil {
		t.Fatalf("SetSlotCustomEmoji btn_play failed: %v", err)
	}

	// 1. When disabled: monochrome icon only, no <tg-emoji>, no IconCustomEmojiId.
	if got := IconHTML(cfg, "bolt"); got != "⌁" {
		t.Fatalf("expected monochrome bolt icon when disabled, got %q", got)
	}
	if got := ButtonIconID(cfg, "btn_updates"); got != "" {
		t.Fatalf("expected empty ButtonIconID when disabled, got %q", got)
	}
	mkOff := StartMarkup(cfg)
	for _, row := range mkOff.InlineKeyboard {
		for _, btn := range row {
			if btn.IconCustomEmojiId != "" {
				t.Fatalf("expected no button custom emoji ID when disabled, got %+v", btn)
			}
		}
	}

	// 2. When enabled: <tg-emoji> in HTML & IconCustomEmojiId on buttons + <tg-emoji> inside <tg-button>.
	cfg.SetPremiumEmojiEnabled(true)
	if got := IconHTML(cfg, "bolt"); got != `<tg-emoji emoji-id="5368324170671202286">⚡</tg-emoji>` {
		t.Fatalf("unexpected premium bolt HTML: %q", got)
	}
	rmOn, _, cleanup := StartRichMessage(cfg, 42, "Ajay")
	defer cleanup()
	if !strings.Contains(rmOn.Html, `<tg-emoji emoji-id="5368324170671202286">⚡</tg-emoji>`) {
		t.Fatalf("expected premium emoji in StartRichMessage HTML: %s", rmOn.Html)
	}
	if !strings.Contains(rmOn.Html, `<tg-emoji emoji-id="5368324170671202287">📢</tg-emoji> Updates`) {
		t.Fatalf("expected premium custom emoji inside <tg-button> for Updates: %s", rmOn.Html)
	}

	mkOn := StartMarkup(cfg)
	foundUpdatesIcon := false
	for _, row := range mkOn.InlineKeyboard {
		for _, btn := range row {
			if btn.Text == "Updates" && btn.IconCustomEmojiId == "5368324170671202287" {
				foundUpdatesIcon = true
			}
		}
	}
	if !foundUpdatesIcon {
		t.Fatalf("expected IconCustomEmojiId on Updates button when enabled: %+v", mkOn.InlineKeyboard)
	}

	// Icon-only button renders solely the <tg-emoji> tag inside <tg-button> when configured.
	playBtn := CallbackButtonWithIcon(cfg, "btn_play", "▷", "player:resume", StylePrimary)
	renderedPlay := renderRichButtonTag(playBtn)
	if renderedPlay != `<tg-button type="callback_data" style="primary" data="player:resume"><tg-emoji emoji-id="5368324170671202288">▶️</tg-emoji></tg-button>` {
		t.Fatalf("unexpected icon-only rich button rendering: %s", renderedPlay)
	}

	// Reload from disk preserves saved IDs.
	if err := LoadEmojiConfig(emojiPath); err != nil {
		t.Fatalf("LoadEmojiConfig failed: %v", err)
	}
	if got := ButtonIconID(cfg, "btn_updates"); got != "5368324170671202287" {
		t.Fatalf("expected reloaded btn_updates ID, got %q", got)
	}

	// Help text must never expose hidden /emoji or /emojiid commands.
	for _, cat := range helpCategories {
		for _, c := range cat.Commands {
			if strings.Contains(strings.ToLower(c.Command), "/emoji") {
				t.Fatalf("help menu leaked hidden command %q", c.Command)
			}
		}
	}
}

func TestSendRichFallbackOnCustomEmojiRejection(t *testing.T) {
	emojiPath := filepath.Join(t.TempDir(), "emojis.json")
	cfg := &config.Config{
		PremiumEmojiEnabled: true,
		EmojiConfigPath:     emojiPath,
	}
	if err := InitIcons(cfg); err != nil {
		t.Fatalf("InitIcons failed: %v", err)
	}
	t.Cleanup(func() {
		_ = InitIcons(nil)
	})
	if _, err := SetSlotCustomEmoji(emojiPath, "ping", "9999999999999999999", "🏓"); err != nil {
		t.Fatalf("SetSlotCustomEmoji failed: %v", err)
	}
	if _, err := SetSlotCustomEmoji(emojiPath, "btn_refresh", "9999999999999999998", "🔄"); err != nil {
		t.Fatalf("SetSlotCustomEmoji failed: %v", err)
	}

	var calls int
	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		calls++
		payloads = append(payloads, body)
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: CUSTOM_EMOJI_INVALID"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":44,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srv.URL},
		},
	}

	rm, mk := PingRichCardFor(cfg, "ANAYA", time.Millisecond, "✓ OK", time.Millisecond, true, true, time.Second, 4)
	msg, err := SendRich(b, -1001, rm, nil, 0, &mk)
	if err != nil || msg == nil {
		t.Fatalf("expected SendRich to recover from CUSTOM_EMOJI_INVALID, err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls (initial + stripped retry), got %d", calls)
	}
	if strings.Contains(payloads[1], "<tg-emoji") || !strings.Contains(payloads[1], "◈ ANAYA Pong!") {
		t.Fatalf("expected stripped fallback to restore monochrome icon in RichMessage, got: %s", payloads[1])
	}
}

func TestShouldFallbackCustomEmojiAndMediaRetry(t *testing.T) {
	if !IsCustomEmojiError(errors.New("Bad Request: wrong custom emoji identifier")) {
		t.Fatalf("expected IsCustomEmojiError to match space-separated 'custom emoji'")
	}
	if !ShouldFallbackCustomEmoji(errors.New("Bad Request: can't parse entities: unsupported tag"), `<tg-emoji emoji-id="5368324170671202286">✨</tg-emoji> hi`) {
		t.Fatalf("expected ShouldFallbackCustomEmoji to match entity parse failure when <tg-emoji> is present")
	}
	if ShouldFallbackCustomEmoji(errors.New("Bad Request: can't parse entities: unsupported tag"), "plain text") {
		t.Fatalf("expected ShouldFallbackCustomEmoji not to trigger on entity parse failure without <tg-emoji>")
	}

	emojiPath := filepath.Join(t.TempDir(), "emojis.json")
	cfg := &config.Config{
		PremiumEmojiEnabled: true,
		EmojiConfigPath:     emojiPath,
	}
	if err := InitIcons(cfg); err != nil {
		t.Fatalf("InitIcons failed: %v", err)
	}
	t.Cleanup(func() {
		_ = InitIcons(nil)
	})
	if _, err := SetSlotCustomEmoji(emojiPath, "brand", "5368324170671202286", "✨"); err != nil {
		t.Fatalf("SetSlotCustomEmoji failed: %v", err)
	}

	var calls int
	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls++
		payloads = append(payloads, string(raw))
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: wrong custom emoji identifier"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":45,"chat":{"id":-1002,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srv.URL},
		},
	}

	mediaBytes := []byte("PNGDATA-RETRY-PAYLOAD")
	rm := RichCardHTML(FormatIconHeading(cfg, "brand", "Test"), `<tg-photo id="banner"/>Body`, "Footer")
	rm.Media = []gotgbot.InputRichMessageMedia{{
		Id:    "banner",
		Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByReader("banner.png", bytes.NewReader(mediaBytes))},
	}}

	msg, err := SendRich(b, -1002, rm, nil, 0, nil)
	if err != nil || msg == nil {
		t.Fatalf("expected SendRich with reader media to succeed on custom emoji retry, err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls (initial + stripped retry), got %d", calls)
	}
	if !strings.Contains(payloads[1], string(mediaBytes)) {
		t.Fatalf("expected retried multipart upload to preserve full reader media payload, got: %s", payloads[1])
	}
	if strings.Contains(payloads[1], "<tg-emoji") || !strings.Contains(payloads[1], "✦ Test") {
		t.Fatalf("expected retried payload to strip custom emoji, got: %s", payloads[1])
	}
}

func TestConcurrentSaveEmojiConfig(t *testing.T) {
	emojiPath := filepath.Join(t.TempDir(), "emojis.json")
	cfg := &config.Config{EmojiConfigPath: emojiPath}
	if err := InitIcons(cfg); err != nil {
		t.Fatalf("InitIcons failed: %v", err)
	}
	t.Cleanup(func() {
		_ = InitIcons(nil)
	})

	slots := []string{"brand", "bolt", "music", "ok", "warn", "ping", "notes", "stats"}
	var wg sync.WaitGroup
	errs := make(chan error, len(slots))
	for i, s := range slots {
		wg.Add(1)
		go func(idx int, slot string) {
			defer wg.Done()
			id := fmt.Sprintf("53683241706712022%02d", idx)
			if _, err := SetSlotCustomEmoji(emojiPath, slot, id, ""); err != nil {
				errs <- err
			}
		}(i, s)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SetSlotCustomEmoji failed: %v", err)
	}

	if err := LoadEmojiConfig(emojiPath); err != nil {
		t.Fatalf("LoadEmojiConfig after concurrent saves failed: %v", err)
	}
	for i, s := range slots {
		want := fmt.Sprintf("53683241706712022%02d", i)
		gotSlot, ok := GetEmojiSlot(s)
		if !ok || gotSlot.EmojiID != want {
			t.Fatalf("slot %q missing after concurrent save: ok=%v got %q, want %q", s, ok, gotSlot.EmojiID, want)
		}
	}
}

func TestPremiumNowPlayingUsesInsideBubbleCapsules(t *testing.T) {
	emojiPath := filepath.Join(t.TempDir(), "emojis.json")
	cfg := &config.Config{
		PremiumEmojiEnabled: true,
		EmojiConfigPath:     emojiPath,
	}
	if err := InitIcons(cfg); err != nil {
		t.Fatalf("InitIcons failed: %v", err)
	}
	t.Cleanup(func() {
		_ = InitIcons(nil)
	})
	for slot, id := range map[string]string{
		"brand":        "5172834782823842584",
		"btn_play":     "5870921127685001066",
		"btn_pause":    "5807945302124012062",
		"btn_skip":     "5807822289965684750",
		"btn_stop":     "5807622114424924272",
		"btn_autoplay": "6005843436479975944",
		"btn_room":     "6007938409857815902",
		"btn_close":    "5807692706507399432",
	} {
		if _, err := SetSlotCustomEmoji(emojiPath, slot, id, ""); err != nil {
			t.Fatalf("SetSlotCustomEmoji(%s) failed: %v", slot, err)
		}
	}

	st := PlayerPanelState{
		ChatID:      -1001,
		Track:       &music.Track{ID: "t1", Title: "Barsaat", DurationSec: 186, DurationText: "3:06", URL: "https://youtu.be/test"},
		RequesterID: 42,
		Requester:   "Ajay",
		ElapsedSec:  15,
		Autoplay:    true,
		LoopMode:    database.LoopOff,
		ColorPhase:  1,
	}

	rm, _, cleanup := NowPlayingRichMessage(cfg, st, "")
	defer cleanup()
	if !ContainsRichButtonRows(rm.Html) {
		t.Fatalf("expected Premium NowPlayingRichMessage to keep inside-bubble <tg-button-row> capsules, got: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, "» •।।||।|॥||||॥।|॥।|।|॥||||॥।|॥।• 3:06") {
		t.Fatalf("expected static waveform bar in NowPlayingRichMessage, got: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, `<tg-emoji emoji-id="5172834782823842584">`) {
		t.Fatalf("expected <tg-emoji> in Premium NowPlayingRichMessage body, got: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, `<tg-emoji emoji-id="5807822289965684750">⏭️</tg-emoji></tg-button>`) || strings.Contains(rm.Html, "‣‣ɪ") {
		t.Fatalf("expected icon-only capsule button without duplicate text icon, got: %s", rm.Html)
	}

	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srv.URL},
		},
	}

	// SendRichAnimated and StartColorAnimation must NOT launch background color edits
	// so sent cards keep static button colors and custom <tg-emoji> icons intact in groups.
	if _, err := SendRichAnimated(b, -1001, rm, nil, 0, &gotgbot.InlineKeyboardMarkup{}); err != nil {
		t.Fatalf("SendRichAnimated failed: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	sendOnlyCalls := len(bodies)
	bodies = nil
	mu.Unlock()
	if sendOnlyCalls != 1 {
		t.Fatalf("expected only initial sendRichMessage without background color edits, got %d requests", sendOnlyCalls)
	}

	// Direct ColorAnimator instances still support cycling + <tg-emoji> preservation and video stabilization.
	anim := NewColorAnimator(15*time.Millisecond, 120*time.Millisecond)
	groupMsg := &gotgbot.Message{MessageId: 77, Chat: gotgbot.Chat{Id: -1001, Type: "supergroup"}}
	anim.Start(b, groupMsg, rm, NowPlayingMarkup(cfg, st))
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(bodies)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	anim.StopAll()

	mu.Lock()
	gotBodies := append([]string(nil), bodies...)
	mu.Unlock()
	if len(gotBodies) < 2 {
		t.Fatalf("expected direct ColorAnimator to run color cycle edits, got %d calls", len(gotBodies))
	}
	if gotBodies[0] == gotBodies[1] {
		t.Fatalf("expected consecutive ColorAnimator edits to shift button colors")
	}
	for i, body := range gotBodies[:2] {
		if !strings.Contains(body, "5172834782823842584") || !strings.Contains(body, "5807822289965684750") {
			t.Fatalf("edit %d dropped custom emoji IDs: %s", i, body)
		}
	}

	// Verify PLAYER_VIDEO-style InputMediaVideo is stabilized via ExtractVideoFileIDs for ColorAnimator ticks.
	videoRM := gotgbot.InputRichMessage{
		Html: playerVideoTag + "\n" + rm.Html,
		Media: []gotgbot.InputRichMessageMedia{{
			Id:    "pvideo",
			Media: gotgbot.InputMediaVideo{Media: gotgbot.InputFileByReader("v.mp4", strings.NewReader("video-bytes"))},
		}},
	}
	sentVideoMsg := &gotgbot.Message{
		MessageId: 78,
		Chat:      gotgbot.Chat{Id: -1001, Type: "supergroup"},
		Video:     &gotgbot.Video{FileId: "BAACAgVideo123"},
	}
	stabilized, ok := stabilizeAnimatedMedia(videoRM, sentVideoMsg, nil)
	if !ok || len(stabilized.Media) != 1 {
		t.Fatalf("expected stabilizeAnimatedMedia to bind video file_id, got ok=%v media=%+v", ok, stabilized.Media)
	}
	if id := inputFileByIDValue(stabilized.Media[0].Media.(gotgbot.InputMediaVideo).Media); id != "BAACAgVideo123" {
		t.Fatalf("expected stabilized InputMediaVideo file_id BAACAgVideo123, got %q", id)
	}
}
