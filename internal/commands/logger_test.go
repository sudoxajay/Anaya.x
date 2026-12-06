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
)

type capturedTGCall struct {
	Method string
	ChatID string
	Body   string
}

func extractChatIDAndText(r *http.Request, raw []byte) (chatID string, searchableBody string) {
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if cid := strings.TrimSpace(r.FormValue("chat_id")); cid != "" {
		rmJSON := r.FormValue("rich_message")
		var rm struct {
			Html string `json:"html"`
		}
		if err := json.Unmarshal([]byte(rmJSON), &rm); err == nil && rm.Html != "" {
			return cid, rm.Html
		}
		return cid, rmJSON + "\n" + r.FormValue("text") + "\n" + string(raw)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err == nil {
		if v, ok := payload["chat_id"]; ok {
			switch n := v.(type) {
			case json.Number:
				chatID = n.String()
			case string:
				chatID = strings.TrimSpace(n)
			}
		}
	}
	return chatID, string(raw)
}

func newMockBotServer(t *testing.T, onCall func(capturedTGCall)) (*httptest.Server, *gotgbot.Bot) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method := strings.TrimPrefix(r.URL.Path, "/bot123:TEST/")
		chatID, searchableBody := extractChatIDAndText(r, raw)

		if onCall != nil {
			onCall(capturedTGCall{
				Method: method,
				ChatID: chatID,
				Body:   searchableBody,
			})
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":77,"chat":{"id":-100999,"type":"supergroup"}}}`))
	}))
	t.Cleanup(srv.Close)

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
	return srv, b
}

func TestHandleMyChatMemberGroupAddRemoveFiltering(t *testing.T) {
	const logGroupID int64 = -100999000111
	const botID int64 = 9000

	var mu sync.Mutex
	var logCalls []capturedTGCall
	_, b := newMockBotServer(t, func(call capturedTGCall) {
		if call.ChatID == "-100999000111" {
			mu.Lock()
			logCalls = append(logCalls, call)
			mu.Unlock()
		}
	})

	cfg := &config.Config{LogGroupID: logGroupID}
	cfg.SetBotIdentity(botID, "ANAYA MUSIC", "AnayaMusicBot")
	deps := &Deps{
		Cfg:    cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	botUser := gotgbot.User{Id: botID, IsBot: true, FirstName: "ANAYA MUSIC", Username: "AnayaMusicBot"}
	actor := gotgbot.User{Id: 8730926868, FirstName: "Ajay", Username: "ajay_user"}
	eventTime := time.Date(2026, time.December, 3, 5, 26, 0, 0, time.FixedZone("IST", 5*3600+30*60)).Unix()

	sendUpdate := func(mcm *gotgbot.ChatMemberUpdated) {
		t.Helper()
		u := &gotgbot.Update{UpdateId: 1, MyChatMember: mcm}
		c := ext.NewContext(b, u, nil)
		if err := deps.HandleMyChatMember(b, c); err != nil && !errors.Is(err, ext.EndGroups) {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// 1. Added to supergroup (left -> member)
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100123456, Title: "Test Music GC", Type: "supergroup"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberLeft{User: botUser},
		NewChatMember: gotgbot.ChatMemberMember{User: botUser},
	})

	// 2. Promoted in same supergroup (member -> administrator): must NOT duplicate add log
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100123456, Title: "Test Music GC", Type: "supergroup"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberMember{User: botUser},
		NewChatMember: gotgbot.ChatMemberAdministrator{User: botUser, CanManageChat: true},
	})

	// 3. Removed from supergroup (administrator -> kicked)
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100123456, Title: "Test Music GC", Username: "testmusicgc", Type: "supergroup"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberAdministrator{User: botUser, CanManageChat: true},
		NewChatMember: gotgbot.ChatMemberBanned{User: botUser},
	})

	// 4. Restricted IsMember=true -> Restricted IsMember=false (removed while restricted)
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100654321, Title: "Restricted Group", Type: "group"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberRestricted{User: botUser, IsMember: true},
		NewChatMember: gotgbot.ChatMemberRestricted{User: botUser, IsMember: false},
	})

	// 5. Private chat block (member -> kicked) and Channel add (left -> admin): both ignored
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: 8730926868, Type: "private"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberMember{User: botUser},
		NewChatMember: gotgbot.ChatMemberBanned{User: botUser},
	})
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100777888999, Title: "News Channel", Type: "channel"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberLeft{User: botUser},
		NewChatMember: gotgbot.ChatMemberAdministrator{User: botUser},
	})

	// 6. Another user's ChatMember update somehow passed with wrong botID: ignored
	sendUpdate(&gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: -100123456, Title: "Other", Type: "group"},
		From:          actor,
		Date:          eventTime,
		OldChatMember: gotgbot.ChatMemberLeft{User: actor},
		NewChatMember: gotgbot.ChatMemberMember{User: actor},
	})

	mu.Lock()
	calls := append([]capturedTGCall(nil), logCalls...)
	mu.Unlock()

	if len(calls) != 3 {
		t.Fatalf("expected 3 logger messages (add, remove, restricted-remove), got %d: %+v", len(calls), calls)
	}
	if !strings.Contains(calls[0].Body, "ʙσᴛ ᴧᴅᴅєᴅ ᴛσ ɢʀσᴜᴘ") || !strings.Contains(calls[0].Body, "ɢʀσᴜᴘ ᴜsєʀηᴧᴍє: N/A") {
		t.Fatalf("unexpected add log payload: %s", calls[0].Body)
	}
	if !strings.Contains(calls[1].Body, "ʙσᴛ ʀєᴍσᴠєᴅ ғʀσᴍ ɢʀσᴜᴘ") || !strings.Contains(calls[1].Body, "ɢʀσᴜᴘ ᴜsєʀηᴧᴍє: @testmusicgc") {
		t.Fatalf("unexpected remove log payload: %s", calls[1].Body)
	}
	if !strings.Contains(calls[2].Body, "ʙσᴛ ʀєᴍσᴠєᴅ ғʀσᴍ ɢʀσᴜᴘ") || !strings.Contains(calls[2].Body, "Restricted Group") {
		t.Fatalf("unexpected restricted remove log payload: %s", calls[2].Body)
	}
}

func TestStartLogsPrivateDMOnly(t *testing.T) {
	const logGroupID int64 = -100999000222

	logCh := make(chan capturedTGCall, 4)
	_, b := newMockBotServer(t, func(call capturedTGCall) {
		if call.ChatID == "-100999000222" {
			logCh <- call
		}
	})

	cfg := &config.Config{
		LogGroupID: logGroupID,
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
	}
	cfg.SetBotIdentity(9000, "ANAYA MUSIC", "AnayaMusicBot")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	deps := &Deps{
		Cfg:    cfg,
		Guard:  middleware.NewGuard(cfg, nil, logger),
		Logger: logger,
	}

	// 1. Group /start must NOT trigger private start logger.
	groupMsg := &gotgbot.Message{
		MessageId: 10,
		Text:      "/start",
		Chat:      gotgbot.Chat{Id: -100555666, Title: "Music Group", Type: "supergroup"},
		From:      &gotgbot.User{Id: 42, FirstName: "Ajay", Username: "ajay"},
	}
	groupCtx := ext.NewContext(b, &gotgbot.Update{UpdateId: 2, Message: groupMsg}, nil)
	if err := deps.Start(b, groupCtx); err != nil && !errors.Is(err, ext.EndGroups) {
		t.Fatalf("group Start failed: %v", err)
	}

	// 2. Private /start help should log payload="help" immediately.
	pmHelpMsg := &gotgbot.Message{
		MessageId: 11,
		Text:      "/start help",
		Chat:      gotgbot.Chat{Id: 42, FirstName: "Ajay", Type: "private"},
		From:      &gotgbot.User{Id: 42, FirstName: "Ajay", Username: "ajay", LanguageCode: "en", IsPremium: true},
	}
	pmHelpCtx := ext.NewContext(b, &gotgbot.Update{UpdateId: 3, Message: pmHelpMsg}, nil)
	if err := deps.Start(b, pmHelpCtx); err != nil && !errors.Is(err, ext.EndGroups) {
		t.Fatalf("PM /start help failed: %v", err)
	}

	select {
	case got := <-logCh:
		if !strings.Contains(got.Body, "sᴛᴧʀᴛ ʟσɢ") || !strings.Contains(got.Body, "help") {
			t.Fatalf("expected /start help logger payload in log group, got: %s", got.Body)
		}
		if strings.Contains(got.Body, "-100555666") {
			t.Fatalf("group /start leaked into logger: %s", got.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PM /start help logger notification")
	}

	// 3. Normal PM /start (without payload) should also notify LOG_GROUP_ID.
	pmMsg := &gotgbot.Message{
		MessageId: 12,
		Text:      "/start",
		Chat:      gotgbot.Chat{Id: 88, FirstName: "Neha", Type: "private"},
		From:      &gotgbot.User{Id: 88, FirstName: "Neha"},
	}
	pmCtx := ext.NewContext(b, &gotgbot.Update{UpdateId: 4, Message: pmMsg}, nil)
	if err := deps.Start(b, pmCtx); err != nil && !errors.Is(err, ext.EndGroups) {
		t.Fatalf("PM /start failed: %v", err)
	}

	select {
	case got := <-logCh:
		if !strings.Contains(got.Body, "88") || !strings.Contains(got.Body, "Neha") || !strings.Contains(got.Body, "ᴜsєʀηᴧᴍє:</b> N/A") {
			t.Fatalf("unexpected normal PM /start logger payload: %s", got.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PM /start logger notification")
	}

	// Ensure no stray logger calls remain (from group /start).
	select {
	case extra := <-logCh:
		t.Fatalf("unexpected extra logger message (likely from group /start): %+v", extra)
	case <-time.After(80 * time.Millisecond):
	}
}
