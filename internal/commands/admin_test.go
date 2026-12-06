package commands

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/keyboards"
)

func TestParseBroadcastArgs(t *testing.T) {
	// Quoted multi-button row + second row + multi-line text + flags.
	opts, err := parseBroadcastArgs("-user -pin -btn \"Updates | https://t.me/AnayaUpdates && Support | @AnayaSupport | green\" -btn 'Add Me | t.me/AnayaBot?startgroup=true | red'\nLine 1\n\nLine 2")
	if err != nil {
		t.Fatalf("parseBroadcastArgs failed: %v", err)
	}
	if !opts.IncludeUsers || !opts.Pin {
		t.Fatalf("expected IncludeUsers & Pin true, got %+v", opts)
	}
	if opts.Text != "Line 1\n\nLine 2" {
		t.Fatalf("expected multiline text preserved, got %q", opts.Text)
	}
	if opts.Markup == nil || len(opts.Markup.InlineKeyboard) != 2 {
		t.Fatalf("expected 2 button rows, got %+v", opts.Markup)
	}
	r0 := opts.Markup.InlineKeyboard[0]
	if len(r0) != 2 || r0[0].Text != "Updates" || r0[0].Url != "https://t.me/AnayaUpdates" || r0[1].Url != "https://t.me/AnayaSupport" || r0[1].Style != keyboards.StyleSuccess {
		t.Fatalf("unexpected row 0: %+v", r0)
	}
	r1 := opts.Markup.InlineKeyboard[1]
	if len(r1) != 1 || r1[0].Url != "https://t.me/AnayaBot?startgroup=true" || r1[0].Style != keyboards.StyleDanger {
		t.Fatalf("unexpected row 1: %+v", r1)
	}

	// Unquoted -btn with spaces in label + trailing announcement text.
	unq, err := parseBroadcastArgs("-btn Join Group | https://t.me/AnayaGroup Hello listeners!")
	if err != nil {
		t.Fatalf("unquoted -btn parse failed: %v", err)
	}
	if unq.Text != "Hello listeners!" || unq.Markup == nil || len(unq.Markup.InlineKeyboard) != 1 || unq.Markup.InlineKeyboard[0][0].Text != "Join Group" {
		t.Fatalf("unexpected unquoted parse result: text=%q mk=%+v", unq.Text, unq.Markup)
	}

	// Unquoted side-by-side && with reply-only (empty text).
	rep, err := parseBroadcastArgs("-btn Updates | https://t.me/A && Support | https://t.me/B")
	if err != nil {
		t.Fatalf("unquoted && parse failed: %v", err)
	}
	if rep.Text != "" || rep.Markup == nil || len(rep.Markup.InlineKeyboard[0]) != 2 {
		t.Fatalf("unexpected reply-only && parse: %+v", rep)
	}

	// Normal text containing hyphens or words like "e-user" must not be stripped.
	plain, err := parseBroadcastArgs("e-user update: new playlist ready!")
	if err != nil {
		t.Fatalf("plain text parse failed: %v", err)
	}
	if plain.IncludeUsers || plain.Text != "e-user update: new playlist ready!" {
		t.Fatalf("unexpected plain parse: %+v", plain)
	}

	// Malformed -btn must return explicit validation error.
	if _, err := parseBroadcastArgs("-btn invalid_without_pipe"); err == nil {
		t.Fatal("expected error for invalid -btn format")
	}
	if _, err := parseBroadcastArgs(`-btn "Bad | javascript:alert(1)"`); err == nil {
		t.Fatal("expected error for non-http URL in -btn")
	}
}

func TestResolveAndSendBroadcastInlineButtons(t *testing.T) {
	var mu sync.Mutex
	var calls []capturedTGCall
	var failFirstStyledCopy bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method := strings.TrimPrefix(r.URL.Path, "/bot123:TEST/")
		r.Body = io.NopCloser(bytes.NewReader(raw))
		chatID := strings.TrimSpace(r.FormValue("chat_id"))
		payload := r.FormValue("reply_markup") + "\n" + r.FormValue("rich_message") + "\n" + string(raw)
		if rmRaw := r.FormValue("rich_message"); rmRaw != "" {
			var rm struct {
				Html string `json:"html"`
			}
			if err := json.Unmarshal([]byte(rmRaw), &rm); err == nil && rm.Html != "" {
				payload = rm.Html
			}
		}

		mu.Lock()
		calls = append(calls, capturedTGCall{Method: method, ChatID: chatID, Body: payload})
		shouldFailStyled := failFirstStyledCopy && method == "copyMessage" && strings.Contains(payload, `"style"`)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if shouldFailStyled {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: BUTTON_TYPE_INVALID style"}`))
			return
		}
		if method == "pinChatMessage" {
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":777,"chat":{"id":-1001,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	cfg := &config.Config{}
	cfg.SetBotIdentity(9000, "ANAYA MUSIC", "AnayaMusicBot")
	b := &gotgbot.Bot{
		Token: "123:TEST",
		User:  gotgbot.User{Id: 9000, IsBot: true, FirstName: "ANAYA MUSIC", Username: "AnayaMusicBot"},
		BotClient: &gotgbot.BaseBotClient{
			Client:             http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{APIURL: srv.URL},
		},
	}
	deps := &Deps{
		Cfg:    cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	// 1. Reply broadcast auto-copies existing buttons & sanitizes WebApp -> safe URL.
	replied := &gotgbot.Message{
		MessageId: 10,
		ReplyMarkup: &gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{
					keyboards.URLButton("Updates", "https://t.me/AnayaUpdates", keyboards.StylePrimary),
					{Text: "Web Link", WebApp: &gotgbot.WebAppInfo{Url: "https://mini.example.com"}, Style: keyboards.StyleSuccess},
				},
			},
		},
	}
	autoMK := deps.resolveBroadcastMarkup(broadcastOptions{}, replied)
	if autoMK == nil || len(autoMK.InlineKeyboard[0]) != 2 || autoMK.InlineKeyboard[0][1].WebApp != nil || autoMK.InlineKeyboard[0][1].Url != "https://mini.example.com" {
		t.Fatalf("expected auto-copied & sanitized markup, got %+v", autoMK)
	}
	if !deps.sendBroadcastItem(b, -1001, -100222, true, replied, "", autoMK, true) {
		t.Fatal("expected reply broadcast to succeed")
	}
	if !deps.sendBroadcastItem(b, -1001, 555, false, replied, "", autoMK, true) {
		t.Fatal("expected user reply broadcast to succeed")
	}

	// 2. Explicit -btn overrides replied message markup + falls back cleanly if styled CopyMessage rejected.
	mu.Lock()
	failFirstStyledCopy = true
	mu.Unlock()
	parsedCustom, err := parseBroadcastArgs(`-btn "Custom | https://t.me/Custom | green"`)
	if err != nil {
		t.Fatalf("parse custom failed: %v", err)
	}
	overrideMK := deps.resolveBroadcastMarkup(parsedCustom, replied)
	if !deps.sendBroadcastItem(b, -1001, -100333, true, replied, "", overrideMK, false) {
		t.Fatal("expected styled-fallback CopyMessage broadcast to succeed")
	}

	// 3. Text broadcast with -btn attaches inside-bubble buttons and preserves newlines.
	mu.Lock()
	failFirstStyledCopy = false
	mu.Unlock()
	parsedText, err := parseBroadcastArgs("-btn \"Listen | https://t.me/AnayaUpdates\"\nLine A\nLine B")
	if err != nil {
		t.Fatalf("parse text failed: %v", err)
	}
	textMK := deps.resolveBroadcastMarkup(parsedText, nil)
	if !deps.sendBroadcastItem(b, -1001, -100444, true, nil, parsedText.Text, textMK, false) {
		t.Fatal("expected text broadcast with buttons to succeed")
	}

	mu.Lock()
	recorded := append([]capturedTGCall(nil), calls...)
	mu.Unlock()

	var sawCopyMarkup, sawGroupPin, sawUserPin, sawRichButtons bool
	for _, c := range recorded {
		if c.Method == "copyMessage" && c.ChatID == "-100222" && strings.Contains(c.Body, "https://t.me/AnayaUpdates") {
			sawCopyMarkup = true
		}
		if c.Method == "pinChatMessage" && c.ChatID == "-100222" {
			sawGroupPin = true
		}
		if c.Method == "pinChatMessage" && c.ChatID == "555" {
			sawUserPin = true
		}
		if c.Method == "sendRichMessage" && c.ChatID == "-100444" && strings.Contains(c.Body, "<tg-button") && strings.Contains(c.Body, "Line A<br/>Line B") {
			sawRichButtons = true
		}
	}
	if !sawCopyMarkup || !sawGroupPin || sawUserPin || !sawRichButtons {
		t.Fatalf("unexpected broadcast API trace: copy=%v groupPin=%v userPin=%v richBtn=%v calls=%+v", sawCopyMarkup, sawGroupPin, sawUserPin, sawRichButtons, recorded)
	}
}
