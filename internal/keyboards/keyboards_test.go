package keyboards

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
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

func TestStartAndPlayerUseDynamicBotNameAndDevButton(t *testing.T) {
	cfg := &config.Config{
		OwnerID:    777888999,
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
		JoinURL:    "https://t.me/AnayaJoin",
		StartMedia: filepath.Join("..", "..", "assets", "welcome.png"),
	}
	cfg.SetBotIdentity(111, "My Custom Bot", "MyCustomMusicBot")

	rm, _, cleanup := StartRichMessage(cfg, 42, "Ajay")
	defer cleanup()
	if len(rm.Media) != 1 || !strings.Contains(rm.Html, `<img src="tg://photo?id=banner"/>`) {
		t.Fatalf("start rich message missing banner media: media=%d html=%s", len(rm.Media), rm.Html)
	}
	if strings.Index(rm.Html, `<img src="tg://photo?id=banner"/>`) > strings.Index(rm.Html, "<blockquote>") {
		t.Fatalf("start rich message banner img must be outside <blockquote>: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, "ʜᴇʏ, ") || !strings.Contains(rm.Html, "Welcome To <a") {
		t.Fatalf("start rich message missing unquoted welcome heading: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, "Enjoy Premium and unlimited Listening experience with My Custom Bot Bot") {
		t.Fatalf("start rich message missing description card: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, "MY CUSTOM BOT  •  MUSIC") ||
		!strings.Contains(rm.Html, "⌁ <code>A NEW SOUND EXPERIENCE</code>") ||
		!strings.Contains(rm.Html, "<code>BORN TO PLAY MUSIC</code>") {
		t.Fatalf("start rich message missing dynamic brand/tagline lines: %s", rm.Html)
	}
	if strings.Contains(rm.Html, "©") || strings.Contains(rm.Html, "🧧") || strings.Contains(rm.Html, "-From @") {
		t.Fatalf("start rich message still contains legacy copyright/from lines: %s", rm.Html)
	}
	if !strings.Contains(rm.Html, "<blockquote") || !strings.Contains(rm.Html, "<aside>❝") || strings.Contains(rm.Html, "<details>") {
		t.Fatalf("start rich message should have banner card + greeting pill, no details: %s", rm.Html)
	}
	if strings.Contains(rm.Html, `align="`) {
		t.Fatalf("buttons must be full-width rows (no align attr): %s", rm.Html)
	}
	if !ContainsRichButtonRows(rm.Html) || strings.Contains(rm.Html, `style="link"`) {
		t.Fatalf("start rich message missing embedded <tg-button-row> buttons: %s", rm.Html)
	}
	if strings.Contains(strings.ToLower(rm.Html), "ishani") {
		t.Fatalf("start rich message still contains Ishani branding: %s", rm.Html)
	}

	startMarkup := StartMarkup(cfg)
	foundAddGroup, foundUpdates, foundSupport, foundDev, foundSource, foundHelp := false, false, false, false, false, false
	for _, row := range startMarkup.InlineKeyboard {
		for _, btn := range row {
			switch {
			case strings.Contains(btn.Text, "Add Me"):
				foundAddGroup = true
				if btn.Style != StyleDanger {
					t.Fatalf("expected Add Me button style danger, got %q", btn.Style)
				}
			case btn.Text == "Updates":
				foundUpdates = true
				if btn.Style != StyleSuccess {
					t.Fatalf("expected Updates button style success, got %q", btn.Style)
				}
			case btn.Text == "Support":
				foundSupport = true
				if btn.Style != StyleSuccess {
					t.Fatalf("expected Support button style success, got %q", btn.Style)
				}
			case btn.CallbackData == "dev:info" || strings.Contains(btn.Text, "𝗗𝗘𝗩𝗘𝗟𝗢𝗣𝗘𝗥"):
				foundDev = true
				if btn.CallbackData != "dev:info" {
					t.Fatalf("expected DEV callback dev:info when OWNER_URL empty, got %q", btn.CallbackData)
				}
				if btn.Style != StyleSuccess {
					t.Fatalf("expected DEV button style success, got %q", btn.Style)
				}
			case btn.CallbackData == "source:contact":
				foundSource = true
				if btn.Style != StyleSuccess {
					t.Fatalf("expected Source Code button style success, got %q", btn.Style)
				}
			case btn.CallbackData == "help:page:1":
				foundHelp = true
				if btn.Style != "" {
					t.Fatalf("expected Help & Commands default dark style '', got %q", btn.Style)
				}
			}
			if strings.Contains(strings.ToLower(btn.Text), "vcless") || strings.Contains(strings.ToLower(btn.Text), "vc-less") {
				t.Fatalf("unexpected VCless button found: %s", btn.Text)
			}
		}
	}
	if !foundAddGroup || !foundUpdates || !foundSupport || !foundDev || !foundSource || !foundHelp {
		t.Fatalf("missing StartMarkup buttons: add=%v updates=%v support=%v dev=%v src=%v help=%v", foundAddGroup, foundUpdates, foundSupport, foundDev, foundSource, foundHelp)
	}
	for _, row := range startMarkup.InlineKeyboard {
		for _, btn := range row {
			if btn.Url != "" && (strings.Contains(btn.Text, "Website") || strings.Contains(btn.Text, "Source Code")) {
				t.Fatal("Source Code must be a callback button, not a URL button")
			}
			if btn.CopyText != nil {
				t.Fatal("Owner ID copy button must be gone from StartMarkup")
			}
		}
	}
	foundSoon := false
	for _, row := range startMarkup.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == "source:contact" {
				foundSoon = true
			}
		}
	}
	if !foundSoon {
		t.Fatal("expected Source Code contact callback button")
	}
	cfg.WebsiteURL = "https://example.com"
	foundSourceWithWebsite := false
	for _, row := range StartMarkup(cfg).InlineKeyboard {
		for _, btn := range row {
			if btn.Text == "Source Code" && btn.CallbackData == "source:contact" {
				foundSourceWithWebsite = true
			}
		}
	}
	if !foundSourceWithWebsite {
		t.Fatal("Source Code callback button missing when WEBSITE_URL is configured")
	}
	cfg.WebsiteURL = ""

	npState := PlayerPanelState{
		ChatID:      -100123,
		Track:       &music.Track{Title: "Sample Song", DurationSec: 185, DurationText: "3:05", Source: "anaya"},
		RequesterID: 42,
		Requester:   "Ajay",
		ElapsedSec:  45,
		Autoplay:    true,
		LoopMode:    database.LoopOff,
	}
	npRich, _, npCleanup := NowPlayingRichMessage(cfg, npState, "")
	defer npCleanup()
	if !strings.Contains(npRich.Html, "Sample Song") || !ContainsRichButtonRows(npRich.Html) {
		t.Fatalf("unexpected NowPlayingRichMessage: %s", npRich.Html)
	}
	if strings.Contains(npRich.Html, "Next Ready") || strings.Contains(npRich.Html, "<details>") || strings.Contains(npRich.Html, `style="link"`) {
		t.Fatalf("NowPlayingRichMessage should hide Next Ready and avoid <details>/link strips: %s", npRich.Html)
	}
	if strings.Contains(strings.ToLower(npRich.Html), "ritesh") || strings.Contains(strings.ToLower(npRich.Html), "ʀɪᴛᴇsʜ") {
		t.Fatalf("NowPlayingRichMessage leaked API provider: %s", npRich.Html)
	}

	npMarkup := NowPlayingMarkup(cfg, npState)
	if len(npMarkup.InlineKeyboard) != 4 || len(npMarkup.InlineKeyboard[1]) != 4 {
		t.Fatalf("expected 4 rows on NowPlayingMarkup (bar, controls, autoplay, close), got %d", len(npMarkup.InlineKeyboard))
	}
	wantBar := "» •।।||।|॥||||॥।|॥।|।|॥||||॥।|॥।• 3:05"
	if gotBar := npMarkup.InlineKeyboard[0][0].Text; gotBar != wantBar {
		t.Fatalf("unexpected static waveform bar %q, want %q", gotBar, wantBar)
	}
	if ProgressBar(99, 185) != ProgressBar(0, 185) {
		t.Fatalf("expected static waveform ProgressBar invariant to elapsed seconds")
	}
	if gotLive := ProgressBar(0, 0); gotLive != "» •।।||।|॥||||॥।|॥।|।|॥||||॥।|॥।• LIVE" {
		t.Fatalf("unexpected LIVE ProgressBar: %q", gotLive)
	}
	if barStyle := npMarkup.InlineKeyboard[0][0].Style; barStyle != "" {
		t.Fatalf("expected dark/default waveform row style '', got %q", barStyle)
	}
	for i, ctrl := range npMarkup.InlineKeyboard[1] {
		if ctrl.Style != StyleSuccess {
			t.Fatalf("expected green control button at index %d, got %+v", i, ctrl)
		}
	}
	if gotAP := npMarkup.InlineKeyboard[2][0]; gotAP.CallbackData != "player:autoplay" || gotAP.Style != StyleDanger {
		t.Fatalf("expected red autoplay row, got %+v", gotAP)
	}
	if gotClose := npMarkup.InlineKeyboard[3][0]; gotClose.Text != "Close" || gotClose.Style != StylePrimary {
		t.Fatalf("expected blue Close button, got %+v", gotClose)
	}
	for _, row := range npMarkup.InlineKeyboard {
		for _, btn := range row {
			if strings.Contains(strings.ToLower(btn.Text), "room") || strings.Contains(strings.ToLower(btn.Text), "vc-less") || btn.CallbackData == "player:room" {
				t.Fatalf("unexpected room button on NowPlayingMarkup: %+v", btn)
			}
			if btn.CallbackData == "cmd:queue:view" || btn.CallbackData == "cmd:lyrics:now" || btn.CallbackData == "dev:info" {
				t.Fatalf("unexpected extra button %q on minimal NowPlayingMarkup", btn.CallbackData)
			}
		}
	}

	searchRM, searchMK := SearchRichMessage(cfg, "test", []music.Track{
		{ID: "abc12345678", Title: "Song One", DurationText: "3:00", Source: "anaya"},
	})
	if strings.Contains(strings.ToLower(searchRM.Html), "yuki") || strings.Contains(searchRM.Html, "<th>API</th>") || !ContainsRichButtonRows(searchRM.Html) || len(searchMK.InlineKeyboard) == 0 {
		t.Fatalf("search UI leaked provider name or missing embedded bubble buttons: %s", searchRM.Html)
	}
	sanitized := SanitizeUserError(errors.New("anaya api HTTP 502 from https://api.example.com/play with anayaapi_secret123 and yuki timeout"))
	if strings.Contains(strings.ToLower(sanitized), "anaya api") || strings.Contains(strings.ToLower(sanitized), "yuki") || strings.Contains(sanitized, "anayaapi_") || strings.Contains(sanitized, "http") {
		t.Fatalf("SanitizeUserError leaked provider/URL/key: %q", sanitized)
	}
	htmlSanitized := SanitizeUserError(errors.New("yuki HTTP 503: <!DOCTYPE html><html><head><title>Application Error</title></head><body><script>bad()</script></body></html>"))
	if strings.Contains(strings.ToLower(htmlSanitized), "<html") || strings.Contains(strings.ToLower(htmlSanitized), "<script") {
		t.Fatalf("SanitizeUserError leaked raw HTML: %q", htmlSanitized)
	}
}

func TestHelpPaginationAndRichTables(t *testing.T) {
	cfg := &config.Config{
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
	}
	for page := 1; page <= 2; page++ {
		mk := HelpPageMarkup(cfg, page)
		if len(mk.InlineKeyboard) != 6 {
			t.Fatalf("page %d expected 6 keyboard rows, got %d", page, len(mk.InlineKeyboard))
		}
		rm, _, cleanup := HelpRichMessage(cfg, page)
		cleanup()
		if !strings.Contains(rm.Html, "<blockquote>") || !ContainsRichButtonRows(rm.Html) {
			t.Fatalf("page %d expected clean blockquote + embedded bubble buttons: %s", page, rm.Html)
		}
		if strings.Contains(rm.Html, "<details>") || strings.Contains(rm.Html, `style="link"`) {
			t.Fatalf("page %d HelpRichMessage should have no <details> or link strips: %s", page, rm.Html)
		}
		if strings.Contains(strings.ToLower(rm.Html), "ritesh") || strings.Contains(strings.ToLower(rm.Html), "yuki") {
			t.Fatalf("help menu leaked API provider name: %s", rm.Html)
		}
	}

	cat, ok := GetHelpCategory("play")
	if !ok {
		t.Fatal("expected play help category")
	}
	catRM := HelpCategoryRichMessage(cfg, cat, 2)
	if !strings.Contains(catRM.Html, "<table bordered striped compact>") || !strings.Contains(catRM.Html, "/play") || !ContainsRichButtonRows(catRM.Html) {
		t.Fatalf("unexpected category rich HTML: %s", catRM.Html)
	}
	if strings.Contains(catRM.Html, "<details>") || strings.Contains(catRM.Html, `style="link"`) {
		t.Fatalf("category rich HTML should use embedded <tg-button-row> instead of <details>/links: %s", catRM.Html)
	}
	legacy := richHTMLToLegacyHTML(catRM.Html)
	if ContainsRichButtons(legacy) || !strings.Contains(legacy, "/play") {
		t.Fatalf("legacy HTML fallback failed cleanly: %s", legacy)
	}

	pingRM, _ := PingRichCard("ANAYA", 15*time.Millisecond, "✅ OK", 4*time.Millisecond, true, true, time.Minute, 12)
	statsRM, _ := StatsRichCard("ANAYA", 10, 2, 50, 1, 0, 0, 24.5)
	idRM, _ := IDRichCard("ANAYA", 42, -100123, 0)
	infoRM, _ := InfoRichCard("ANAYA", 42, "Ajay", "ajay", "Owner")
	qRM, _ := QueueRichMessage(cfg, nil, nil, false, database.LoopOff, false, 1.0, 0)
	lyricsRM, _ := LyricsRichCard("ANAYA", "Track", "Artist", "Line 1\nLine 2")
	for _, card := range []gotgbot.InputRichMessage{pingRM, statsRM, idRM, infoRM, qRM, lyricsRM} {
		if !ContainsRichButtonRows(card.Html) {
			t.Fatalf("expected embedded <tg-button-row> inside command bubble: %s", card.Html)
		}
	}
}

func TestAttachableRichMessageMultipart(t *testing.T) {
	rm := gotgbot.InputRichMessage{
		Html: `<img src="tg://photo?id=banner"/>`,
		Media: []gotgbot.InputRichMessageMedia{
			{
				Id:    "banner",
				Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByReader("banner.png", bytes.NewReader([]byte("PNGDATA")))},
			},
		},
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	att := AttachableRichMessage{InputRichMessage: rm}
	if err := att.Attach("rich_message", mw); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	_ = mw.Close()

	encoded, err := json.Marshal(att)
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}
	if !strings.Contains(string(encoded), "attach://rich_message_media_0_banner") {
		t.Fatalf("expected attach:// reference in marshaled JSON, got: %s", string(encoded))
	}
}

func TestRemoteThumbFallbackAndByFileIDPanel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	}))
	defer srv.Close()

	fallbackPath := filepath.Join(t.TempDir(), "fallback.png")
	if err := os.WriteFile(fallbackPath, bytes.Repeat([]byte("A"), 2048), 0o600); err != nil {
		t.Fatalf("write fallback image: %v", err)
	}

	media, cleanup, ok := OpenRichPhotoWithFallback("thumb", srv.URL+"/dead.jpg", fallbackPath)
	defer cleanup()
	if !ok || media.Id != "thumb" {
		t.Fatalf("expected OpenRichPhotoWithFallback to use local fallback on HTTP 404, ok=%v", ok)
	}

	cfg := &config.Config{}
	cfg.SetBotIdentity(1, "ANAYA MUSIC", "AnayaBot")
	rm := NowPlayingRichMessageByFileID(cfg, PlayerPanelState{
		ChatID:      -100,
		Track:       &music.Track{Title: "Stable Thumb Track", DurationSec: 90, DurationText: "1:30"},
		RequesterID: 55,
		Requester:   "Ajay",
	}, "AgACAgUAAxkBAAI_cached_file_id")
	if len(rm.Media) != 1 || !strings.Contains(rm.Html, `<img src="tg://photo?id=thumb"/>`) {
		t.Fatalf("expected file_id thumbnail preserved on panel refresh, got media=%d html=%s", len(rm.Media), rm.Html)
	}
}

func TestThreeSecondColorCyclingAndAnimator(t *testing.T) {
	if BoldSans("ADMIN") != "𝗔𝗗𝗠𝗜𝗡" {
		t.Fatalf("unexpected BoldSans output: %q", BoldSans("ADMIN"))
	}
	base := `<tg-button-row align="center">` + "\n" +
		`<tg-button type="callback_data" style="primary" data="a">One</tg-button>` + "\n" +
		`<tg-button type="callback_data" style="success" data="b">Two</tg-button>` + "\n" +
		`<tg-button type="callback_data" style="danger" data="c">Three</tg-button>` + "\n" +
		`<tg-button type="callback_data" data="d">Bar</tg-button>` + "\n" +
		`</tg-button-row>`

	p1 := CycleRichButtonsHTML(base, 1)
	if !strings.Contains(p1, `style="success" data="a"`) ||
		!strings.Contains(p1, `style="danger" data="b"`) ||
		!strings.Contains(p1, `style="primary" data="c"`) ||
		!strings.Contains(p1, `<tg-button type="callback_data" data="d">Bar</tg-button>`) {
		t.Fatalf("unexpected phase 1 HTML rotation: %s", p1)
	}
	p2 := CycleRichButtonsHTML(base, 2)
	if !strings.Contains(p2, `style="danger" data="a"`) ||
		!strings.Contains(p2, `style="primary" data="b"`) ||
		!strings.Contains(p2, `style="success" data="c"`) {
		t.Fatalf("unexpected phase 2 HTML rotation: %s", p2)
	}

	if got := RetryAfterSeconds(errors.New("Too Many Requests: retry after 7")); got != 7 {
		t.Fatalf("expected retry_after 7, got %d", got)
	}
	if !IsMessageGoneError(errors.New("Bad Request: message to edit not found")) {
		t.Fatal("expected IsMessageGoneError to detect deleted message")
	}

	var mu sync.Mutex
	editsByMsg := make(map[string][]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		msgKey := "other"
		switch {
		case strings.Contains(body, "Pong"):
			msgKey = "ping"
		case strings.Contains(body, "Live Stats"):
			msgKey = "stats"
		}
		mu.Lock()
		editsByMsg[msgKey] = append(editsByMsg[msgKey], body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	botClient := &gotgbot.BaseBotClient{
		Client: http.Client{Timeout: 2 * time.Second},
		DefaultRequestOpts: &gotgbot.RequestOpts{
			APIURL: srv.URL,
		},
	}
	b := &gotgbot.Bot{
		Token:     "123:TEST",
		BotClient: botClient,
	}

	anim := NewColorAnimator(20*time.Millisecond, 250*time.Millisecond)
	msgPing := &gotgbot.Message{
		MessageId: 77,
		Chat:      gotgbot.Chat{Id: -1001, Type: "supergroup"},
	}
	msgStats := &gotgbot.Message{
		MessageId: 88,
		Chat:      gotgbot.Chat{Id: -1001, Type: "supergroup"},
	}
	rmPing, mkPing := PingRichCard("ANAYA", time.Millisecond, "✅ OK", time.Millisecond, true, true, time.Second, 8)
	rmStats, mkStats := StatsRichCard("ANAYA", 10, 2, 50, 1, 0, 0, 24.5)
	anim.Start(b, msgPing, rmPing, mkPing)
	anim.Start(b, msgStats, rmStats, mkStats)

	deadline := time.Now().Add(450 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n1 := len(editsByMsg["ping"])
		n2 := len(editsByMsg["stats"])
		mu.Unlock()
		if n1 >= 2 && n2 >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	anim.StopAll()

	mu.Lock()
	pings := append([]string(nil), editsByMsg["ping"]...)
	stats := append([]string(nil), editsByMsg["stats"]...)
	mu.Unlock()
	if len(pings) < 2 || len(stats) < 2 {
		t.Fatalf("expected simultaneous color-rotation edits on both panels in same chat, got ping=%d stats=%d", len(pings), len(stats))
	}
	if pings[0] == pings[1] || stats[0] == stats[1] {
		t.Fatalf("expected consecutive animated edits to cycle button colors")
	}
}

func TestAnswerGuestStartUsesStartCardAndFallbacks(t *testing.T) {
	cfg := &config.Config{
		OwnerID:    777888999,
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
		JoinURL:    "https://t.me/AnayaJoin",
		StartMedia: "https://example.com/start.jpg",
	}
	cfg.SetBotIdentity(111, "My Custom Bot", "MyCustomMusicBot")

	guestMK := GuestStartMarkup(cfg)
	foundHelpURL := false
	for _, row := range guestMK.InlineKeyboard {
		for _, btn := range row {
			if btn.Text == "Help & Commands" && btn.Url == "https://t.me/MyCustomMusicBot?start=help" {
				foundHelpURL = true
			}
		}
	}
	if !foundHelpURL {
		t.Fatalf("expected Help & Commands deep link URL in GuestStartMarkup, got %+v", guestMK.InlineKeyboard)
	}

	capHTML := StartGuestCaption(cfg, 42, "Ajay")
	if !strings.Contains(capHTML, "Welcome To") || !strings.Contains(capHTML, "A NEW SOUND EXPERIENCE") || !strings.Contains(capHTML, "BORN TO PLAY MUSIC") {
		t.Fatalf("StartGuestCaption missing /start card content: %s", capHTML)
	}

	var calls int
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			// Simulate Telegram rejecting InputRichMessageContent with unuploaded URL so rich no-media fallback triggers.
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: only previously uploaded files may be used"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_1"}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srv.URL,
			},
		},
	}

	if err := AnswerGuestStart(b, cfg, "gq_123", 42, "Ajay"); err != nil {
		t.Fatalf("AnswerGuestStart failed: %v", err)
	}
	if calls != 2 || len(bodies) != 2 {
		t.Fatalf("expected 2 answerGuestQuery attempts (rich+media -> rich-inside-buttons), got %d", calls)
	}
	if !strings.Contains(bodies[1], "gq_123") || !strings.Contains(bodies[1], `"type":"article"`) || !strings.Contains(bodies[1], "rich_message") || !strings.Contains(bodies[1], "tg-button-row") {
		t.Fatalf("expected rich inside-button fallback payload for guest query, got %s", bodies[1])
	}

	// Verify InitFileIDCache loads persisted file_ids so Guest Mode includes both banner photo and inside-bubble buttons.
	cacheFile := filepath.Join(t.TempDir(), "rich_file_ids.json")
	if err := os.WriteFile(cacheFile, []byte(`{"https://example.com/start.jpg":"AgACAgUAA_TEST_FILE_ID"}`), 0o644); err != nil {
		t.Fatalf("write temp file_id cache: %v", err)
	}
	InitFileIDCache(cacheFile)
	defer func() {
		fileIDMu.Lock()
		fileIDCachePath = ""
		delete(fileIDCache, cfg.StartMedia)
		fileIDMu.Unlock()
	}()

	var cachedBody string
	srvCached := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		cachedBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_2"}}`))
	}))
	defer srvCached.Close()

	bCached := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srvCached.URL,
			},
		},
	}
	if err := AnswerGuestStart(bCached, cfg, "gq_456", 42, "Ajay"); err != nil {
		t.Fatalf("AnswerGuestStart with cached file_id failed: %v", err)
	}
	if !strings.Contains(cachedBody, "AgACAgUAA_TEST_FILE_ID") || !strings.Contains(cachedBody, "tg-button-row") {
		t.Fatalf("expected cached file_id + inside-bubble buttons in guest payload, got %s", cachedBody)
	}
}

func TestEditSupersededAndRateLimitStopWithoutFallbackStorm(t *testing.T) {
	if !IsEditSupersededError(errors.New("unable to editMessageText: Bad Request: canceled by new edit message request")) {
		t.Fatal("expected IsEditSupersededError to detect superseded edit")
	}

	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: canceled by new edit message request"}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srv.URL,
			},
		},
	}
	msg := &gotgbot.Message{MessageId: 99, Chat: gotgbot.Chat{Id: -100123}}
	rm := gotgbot.InputRichMessage{
		Html: `<figure><img src="tg://photo?id=abc"/></figure><b>Track</b>`,
		Media: []gotgbot.InputRichMessageMedia{
			{
				Id:    "abc",
				Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByID("abc")},
			},
		},
	}
	err := EditRich(b, msg, rm, gotgbot.InlineKeyboardMarkup{})
	if !IsEditSupersededError(err) {
		t.Fatalf("expected superseded error returned cleanly, got %v", err)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("expected exactly 1 Telegram API call on superseded edit (no fallback storm), got %d", gotCalls)
	}

	gcErr := SanitizeUserError(errors.New("sending PhoneLeaveGroupCall: [GROUPCALL_FORBIDDEN] The group call has already ended. (method: PhoneLeaveGroupCall) (code 403)"))
	if gcErr != "Voice chat has already ended." {
		t.Fatalf("expected sanitized closed-VC message, got %q", gcErr)
	}
}

func TestLoggerCardsAndISTFormatting(t *testing.T) {
	// 2026-12-02 23:56 UTC == 2026-12-03 05:26 IST (+05:30).
	ts := time.Date(2026, time.December, 2, 23, 56, 0, 0, time.UTC)
	if got := FormatISTTime(ts); got != "03 Dec 2026 • 05:26" {
		t.Fatalf("FormatISTTime mismatch: got %q", got)
	}

	removedRM, removedMK := GroupMembershipLogRichCard(GroupMembershipLogEvent{
		Added: false,
		Chat: gotgbot.Chat{
			Id:       -1008730926868,
			Title:    "Soul <Music> & Chill",
			Username: "",
			Type:     "supergroup",
		},
		Actor: &gotgbot.User{
			Id:        8730926868,
			FirstName: "Ajay",
			LastName:  "Bir",
			Username:  "ajay_test",
		},
		Timestamp: ts,
	})
	for _, want := range []string{
		"◈ ʙσᴛ ʀєᴍσᴠєᴅ ғʀσᴍ ɢʀσᴜᴘ",
		"ɢʀσᴜᴘ ηᴧᴍє: Soul &lt;Music&gt; &amp; Chill",
		"ɢʀσᴜᴘ ɪᴅ: <code>-1008730926868</code>",
		"ɢʀσᴜᴘ ᴜsєʀηᴧᴍє: N/A",
		`ʀєᴍσᴠєᴅ ʙʏ: <a href="tg://user?id=8730926868">Ajay Bir</a>`,
		"ᴜsєʀ ɪᴅ: <code>8730926868</code>",
		"ᴜsєʀ ᴜsєʀηᴧᴍє: @ajay_test",
		"ᴛɪᴍє: <code>03 Dec 2026 • 05:26</code>",
	} {
		if !strings.Contains(removedRM.Html, want) {
			t.Fatalf("removed log card missing %q in HTML:\n%s", want, removedRM.Html)
		}
	}
	if !ContainsRichButtonRows(removedRM.Html) {
		t.Fatalf("removed log card missing embedded rich buttons: %s", removedRM.Html)
	}
	if len(removedMK.InlineKeyboard) != 2 || len(removedMK.InlineKeyboard[1]) != 1 || removedMK.InlineKeyboard[1][0].Url != "https://t.me/ajay_test" {
		t.Fatalf("unexpected removed log keyboard layout: %+v", removedMK.InlineKeyboard)
	}
	legacyRemoved := richHTMLToLegacyHTML(removedRM.Html)
	if !strings.Contains(legacyRemoved, "ɢʀσᴜᴘ ηᴧᴍє: Soul &lt;Music&gt; &amp; Chill\nɢʀσᴜᴘ ɪᴅ:") {
		t.Fatalf("legacy HTML fallback did not preserve line breaks: %s", legacyRemoved)
	}

	addedRM, addedMK := GroupMembershipLogRichCard(GroupMembershipLogEvent{
		Added: true,
		Chat: gotgbot.Chat{
			Id:       -1001122334455,
			Title:    "Anaya Club",
			Username: "@AnayaClub",
			Type:     "supergroup",
		},
		Actor: &gotgbot.User{
			Id:        998877,
			FirstName: "Ravi",
		},
		Timestamp: ts,
	})
	for _, want := range []string{
		"◈ ʙσᴛ ᴧᴅᴅєᴅ ᴛσ ɢʀσᴜᴘ",
		"ɢʀσᴜᴘ ᴜsєʀηᴧᴍє: @AnayaClub",
		`ᴧᴅᴅєᴅ ʙʏ: <a href="tg://user?id=998877">Ravi</a>`,
		"ᴜsєʀ ᴜsєʀηᴧᴍє: N/A",
	} {
		if !strings.Contains(addedRM.Html, want) {
			t.Fatalf("added log card missing %q in HTML:\n%s", want, addedRM.Html)
		}
	}
	if len(addedMK.InlineKeyboard) != 2 || addedMK.InlineKeyboard[1][0].Url != "https://t.me/AnayaClub" {
		t.Fatalf("expected Open Group button when group username exists: %+v", addedMK.InlineKeyboard)
	}
	for _, row := range addedMK.InlineKeyboard {
		for _, btn := range row {
			if strings.HasPrefix(btn.Url, "tg://user?id=") {
				t.Fatalf("logger URL buttons must never use tg://user?id=: %+v", btn)
			}
		}
	}

	startRM, startMK := StartLogRichCard(StartLogEvent{
		BotName: "ANAYA MUSIC",
		User: &gotgbot.User{
			Id:           55443322,
			FirstName:    "Priya",
			LastName:     "<3",
			Username:     "priya_music",
			LanguageCode: "en",
			IsPremium:    true,
		},
		StartArg:  "room_42",
		Timestamp: ts,
	})
	for _, want := range []string{
		"✦ ANAYA MUSIC • sᴛᴧʀᴛ ʟσɢ",
		"▸ ʙσᴛ sᴛᴧʀᴛєᴅ ɪη ᴘᴍ",
		`• <b>ηᴧᴍє:</b> <a href="tg://user?id=55443322">Priya &lt;3</a>`,
		"# <b>ᴜsєʀ ɪᴅ:</b> <code>55443322</code>",
		"↗ <b>ᴜsєʀηᴧᴍє:</b> @priya_music",
		"◎ <b>ʟᴧηɢᴜᴧɢє:</b> <code>EN</code>",
		"◆ <b>ᴘʀєᴍɪᴜᴍ:</b> ✦ Yes",
		"# <b>ᴘᴧʏʟσᴧᴅ:</b> <code>room_42</code>",
		"◷ <b>ᴛɪᴍє:</b> <code>03 Dec 2026 • 05:26</code>",
	} {
		if !strings.Contains(startRM.Html, want) {
			t.Fatalf("start log card missing %q in HTML:\n%s", want, startRM.Html)
		}
	}
	if len(startMK.InlineKeyboard) != 1 || len(startMK.InlineKeyboard[0]) != 2 || startMK.InlineKeyboard[0][1].Url != "https://t.me/priya_music" {
		t.Fatalf("unexpected start log keyboard: %+v", startMK.InlineKeyboard)
	}

	noUserRM, noUserMK := StartLogRichCard(StartLogEvent{
		BotName:   "ANAYA MUSIC",
		User:      &gotgbot.User{Id: 101, FirstName: "Guest"},
		Timestamp: ts,
	})
	if strings.Contains(noUserRM.Html, "ᴘᴧʏʟσᴧᴅ") || !strings.Contains(noUserRM.Html, "↗ <b>ᴜsєʀηᴧᴍє:</b> N/A") || !strings.Contains(noUserRM.Html, "◆ <b>ᴘʀєᴍɪᴜᴍ:</b> No") {
		t.Fatalf("unexpected minimal start log card: %s", noUserRM.Html)
	}
	if len(noUserMK.InlineKeyboard) != 1 || len(noUserMK.InlineKeyboard[0]) != 1 || noUserMK.InlineKeyboard[0][0].CopyText == nil {
		t.Fatalf("expected only Copy User ID button when username absent: %+v", noUserMK.InlineKeyboard)
	}
}

func TestGuestModeWebAppSanitizationAndFallbacks(t *testing.T) {
	cfg := &config.Config{
		OwnerID:    777888999,
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
		StartMedia: filepath.Join("..", "..", "assets", "welcome.png"),
	}
	cfg.SetBotIdentity(111, "ANAYA MUSIC", "AnayaMusicBot")

	guestMK := GuestStartMarkup(cfg)
	for _, row := range guestMK.InlineKeyboard {
		for _, btn := range row {
			if btn.WebApp != nil {
				t.Fatalf("GuestStartMarkup must never include forbidden WebApp button: %+v", btn)
			}
			if strings.Contains(strings.ToLower(btn.Text), "room") || strings.Contains(strings.ToLower(btn.Text), "vc-less") {
				t.Fatalf("unexpected room button in GuestStartMarkup: %+v", btn)
			}
		}
	}

	sanitizedMK := SanitizeGuestMarkup(cfg, gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: "Web", WebApp: &gotgbot.WebAppInfo{Url: "https://example.com/app"}, Style: StyleSuccess},
			{Text: "Bad", WebApp: &gotgbot.WebAppInfo{Url: "javascript:alert(1)"}},
		}},
	})
	if len(sanitizedMK.InlineKeyboard) != 1 || len(sanitizedMK.InlineKeyboard[0]) != 1 || sanitizedMK.InlineKeyboard[0][0].WebApp != nil || sanitizedMK.InlineKeyboard[0][0].Url != "https://example.com/app" {
		t.Fatalf("expected valid WebApp button converted to URL button and invalid dropped, got %+v", sanitizedMK)
	}

	_, noMedia, _ := StartGuestRichVariants(cfg, 42, "Ajay")
	if strings.Contains(noMedia.Html, `type="web_app"`) {
		t.Fatalf("Guest rich card must not embed web_app rich buttons: %s", noMedia.Html)
	}

	// Simulate Telegram rejecting <tg-button-row> inside InputRichMessageContent so stripped Rich + ReplyMarkup succeeds.
	var payloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		payloads = append(payloads, body)
		w.Header().Set("Content-Type", "application/json")
		if len(payloads) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: BUTTON_TYPE_INVALID"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_guest_1"}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srv.URL,
			},
		},
	}

	if err := AnswerGuestStart(b, cfg, "gq_rich_btn", 42, "Ajay"); err != nil {
		t.Fatalf("AnswerGuestStart should recover cleanly when <tg-button-row> is rejected: %v", err)
	}
	if len(payloads) != 2 || strings.Contains(payloads[1], "tg-button-row") || !strings.Contains(payloads[1], "reply_markup") {
		t.Fatalf("expected 2nd attempt to strip <tg-button-row> and attach ReplyMarkup, got calls=%d body=%v", len(payloads), payloads)
	}

	// Verify AnswerGuestSong strips secret api_key thumbnails and includes song deep-link + no WebApp button.
	var songPayloads []string
	srvSong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		songPayloads = append(songPayloads, string(raw))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_song_1"}}`))
	}))
	defer srvSong.Close()
	bSong := &gotgbot.Bot{
		Token:     "123:TEST",
		BotClient: &gotgbot.BaseBotClient{Client: http.Client{Timeout: 2 * time.Second}, DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srvSong.URL}},
	}
	err := AnswerGuestSong(bSong, cfg, "gq_song_1", &music.Track{
		ID:           "abc12345678",
		Title:        "Kesariya",
		Artist:       "Arijit Singh",
		DurationSec:  268,
		DurationText: "4:28",
		Thumbnail:    "https://secret.example.com/thumb.jpg?api_key=LEAKED",
		URL:          "https://www.youtube.com/watch?v=abc12345678",
	})
	if err != nil {
		t.Fatalf("AnswerGuestSong failed: %v", err)
	}
	if len(songPayloads) != 1 || strings.Contains(songPayloads[0], "LEAKED") || !strings.Contains(songPayloads[0], "song_abc12345678") || strings.Contains(songPayloads[0], `"web_app"`) {
		t.Fatalf("unexpected AnswerGuestSong payload: %v", songPayloads)
	}

	// Verify EditInlineGuestRich cleanly strips local FileReader media on inline_message_id edits.
	var editBody string
	srvEdit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		editBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srvEdit.Close()
	bEdit := &gotgbot.Bot{
		Token:     "123:TEST",
		BotClient: &gotgbot.BaseBotClient{Client: http.Client{Timeout: 2 * time.Second}, DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srvEdit.URL}},
	}
	rmHelp, _, cleanupHelp := HelpRichMessage(cfg, 1)
	defer cleanupHelp()
	if err := EditInlineGuestRich(bEdit, cfg, "im_edit_1", rmHelp, HelpPageMarkup(cfg, 1)); err != nil {
		t.Fatalf("EditInlineGuestRich failed: %v", err)
	}
	if !strings.Contains(editBody, "im_edit_1") || strings.Contains(editBody, "help_banner") {
		t.Fatalf("expected inline edit for im_edit_1 with unuploaded local media stripped: %s", editBody)
	}
}
