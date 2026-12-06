package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/config"
	"anayamusic/internal/middleware"
	"anayamusic/internal/music"
)

func TestParseGuestInput(t *testing.T) {
	cases := []struct {
		text    string
		botUser string
		action  string
		query   string
	}{
		{"@AnayaMusicBot", "AnayaMusicBot", "start", ""},
		{"@anayamusicbot, start", "AnayaMusicBot", "start", ""},
		{"@AnayaMusicBot /start help", "AnayaMusicBot", "help", ""},
		{"@AnayaMusicBot help", "AnayaMusicBot", "help", ""},
		{"@AnayaMusicBot lyrics Tum Hi Ho", "AnayaMusicBot", "lyrics", "Tum Hi Ho"},
		{"@AnayaMusicBot /lyrics Arijit Singh - Kesariya", "AnayaMusicBot", "lyrics", "Arijit Singh - Kesariya"},
		{"@AnayaMusicBot /play Apna Bana Le", "AnayaMusicBot", "song", "Apna Bana Le"},
		{"@AnayaMusicBot song Softly Karan Aujla", "AnayaMusicBot", "song", "Softly Karan Aujla"},
		{"@AnayaMusicBot Kesariya", "AnayaMusicBot", "song", "Kesariya"},
		{"@SomeBot play Shayad", "", "song", "Shayad"},
	}

	for _, tc := range cases {
		act, q := parseGuestInput(tc.text, tc.botUser)
		if act != tc.action || q != tc.query {
			t.Fatalf("parseGuestInput(%q, %q) = (%q, %q), want (%q, %q)", tc.text, tc.botUser, act, q, tc.action, tc.query)
		}
	}
}

func TestGuestModeHandlesCommandsAnonAdminAndPMDeepLink(t *testing.T) {
	var mu sync.Mutex
	var guestCalls []capturedTGCall
	var pmAudioSent bool
	var apiSrvURL string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method := strings.TrimPrefix(r.URL.Path, "/bot123:TEST/")

		switch {
		case strings.HasPrefix(r.URL.Path, "/api/search"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"id":       "guestVid001",
						"title":    "Apna Bana Le (Full Audio)",
						"artist":   "Arijit Singh",
						"duration": "4:21",
					},
				},
			})
			return
		case strings.HasPrefix(r.URL.Path, "/lyrics"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":  "Kesariya",
				"artist": "Arijit Singh",
				"lyrics": "Kesariya tera ishq hai piya",
			})
			return
		case strings.HasPrefix(r.URL.Path, "/info/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "guestVid001",
				"title":    "Apna Bana Le",
				"artist":   "Arijit Singh",
				"duration": "4:21",
			})
			return
		case strings.HasPrefix(r.URL.Path, "/stream/"):
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 512))
			return
		}

		chatID, searchable := extractChatIDAndText(r, raw)
		mu.Lock()
		if method == "answerGuestQuery" {
			guestCalls = append(guestCalls, capturedTGCall{Method: method, ChatID: chatID, Body: searchable})
		}
		if method == "sendAudio" {
			pmAudioSent = true
		}
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if method == "answerGuestQuery" {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_ok"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":99,"chat":{"id":42,"type":"private"}}}`))
	}))
	defer srv.Close()
	apiSrvURL = srv.URL

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		SupportURL:      "https://t.me/AnayaSupport",
		UpdatesURL:      "https://t.me/AnayaUpdates",
		HTTPTimeout:     2 * time.Second,
		DownloadTimeout: 3 * time.Second,
		FFmpegPath:      "nonexistent-ffmpeg-binary",
	}
	cfg.SetBotIdentity(9000, "ANAYA MUSIC", "AnayaMusicBot")

	musicSvc := music.NewService(
		music.NewRiteshClient("", "", 2*time.Second, 3*time.Second),
		music.NewYukiClient(apiSrvURL, apiSrvURL, "ykey", 2*time.Second, 3*time.Second),
		music.NewCache(5*time.Minute),
		t.TempDir(),
		2,
		logger,
	)

	b := &gotgbot.Bot{
		Token: "123:TEST",
		User:  gotgbot.User{Id: 9000, IsBot: true, FirstName: "ANAYA MUSIC", Username: "AnayaMusicBot"},
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srv.URL,
			},
		},
	}

	deps := &Deps{
		Cfg:    cfg,
		Music:  musicSvc,
		Guard:  middleware.NewGuard(cfg, nil, logger),
		Logger: logger,
	}

	invokeGuest := func(qID, text string, from *gotgbot.User) {
		t.Helper()
		gm := &gotgbot.Message{
			MessageId:    1,
			GuestQueryId: qID,
			Text:         text,
			Chat:         gotgbot.Chat{Id: -100456, Title: "External Group", Type: "supergroup"},
			From:         from,
		}
		u := &gotgbot.Update{UpdateId: 10, GuestMessage: gm}
		if err := deps.Guest(b, ext.NewContext(b, u, nil)); err != nil && !errors.Is(err, ext.EndGroups) {
			t.Fatalf("Guest(%q) error: %v", text, err)
		}
	}

	human := &gotgbot.User{Id: 42, FirstName: "Ajay"}
	anonAdmin := &gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}
	otherBot := &gotgbot.User{Id: 55555, IsBot: true, FirstName: "SpamBot"}

	invokeGuest("gq_start", "@AnayaMusicBot", human)
	invokeGuest("gq_help", "@AnayaMusicBot help", anonAdmin)
	invokeGuest("gq_lyrics", "@AnayaMusicBot lyrics Kesariya", human)
	invokeGuest("gq_song", "@AnayaMusicBot /play Apna Bana Le", human)
	invokeGuest("gq_ignored_bot", "@AnayaMusicBot", otherBot)

	mu.Lock()
	calls := append([]capturedTGCall(nil), guestCalls...)
	mu.Unlock()

	if len(calls) != 4 {
		t.Fatalf("expected 4 answered guest queries (start, help via anonAdmin, lyrics, song; bot ignored), got %d: %+v", len(calls), calls)
	}
	if !strings.Contains(calls[0].Body, "Welcome To") || strings.Contains(calls[0].Body, "web_app") {
		t.Fatalf("unexpected guest start card body: %s", calls[0].Body)
	}
	if !strings.Contains(calls[1].Body, "sᴜᴘᴘᴏʀᴛ ᴄʜᴀᴛ") {
		t.Fatalf("expected anonymous admin help card, got: %s", calls[1].Body)
	}
	if !strings.Contains(calls[2].Body, "Kesariya tera ishq hai piya") {
		t.Fatalf("expected guest lyrics card, got: %s", calls[2].Body)
	}
	if !strings.Contains(calls[3].Body, "Apna Bana Le") || !strings.Contains(calls[3].Body, "song_guestVid001") {
		t.Fatalf("expected guest song card with PM MP3 deep link, got: %s", calls[3].Body)
	}

	// Verify PM deep link `/start song_guestVid001` actually resolves and sends MP3 audio.
	pmMsg := &gotgbot.Message{
		MessageId: 50,
		Text:      "/start song_guestVid001",
		Chat:      gotgbot.Chat{Id: 42, FirstName: "Ajay", Type: "private"},
		From:      human,
	}
	if err := deps.Start(b, ext.NewContext(b, &gotgbot.Update{UpdateId: 20, Message: pmMsg}, nil)); err != nil && !errors.Is(err, ext.EndGroups) {
		t.Fatalf("PM /start song_guestVid001 failed: %v", err)
	}
	mu.Lock()
	gotAudio := pmAudioSent
	mu.Unlock()
	if !gotAudio {
		t.Fatal("expected /start song_guestVid001 deep link to download and send MP3 audio in PM")
	}
}
