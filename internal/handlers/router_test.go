package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"anayamusic/internal/callbacks"
	"anayamusic/internal/commands"
	"anayamusic/internal/config"
	"anayamusic/internal/middleware"
)

func TestRegisterRoutesMyChatMemberAndStartLogger(t *testing.T) {
	const logGroupID int64 = -100888777666
	const botID int64 = 9000

	logBodies := make(chan string, 4)
	guestQueries := make(chan string, 4)
	inlineEdits := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		method := strings.TrimPrefix(r.URL.Path, "/bot123:TEST/")
		r.Body = io.NopCloser(bytes.NewReader(raw))
		chatID := strings.TrimSpace(r.FormValue("chat_id"))
		rmJSON := r.FormValue("rich_message")
		searchable := rmJSON + "\n" + r.FormValue("text") + "\n" + string(raw)
		var rm struct {
			Html string `json:"html"`
		}
		if err := json.Unmarshal([]byte(rmJSON), &rm); err == nil && rm.Html != "" {
			searchable = rm.Html
		}
		if method == "answerGuestQuery" {
			guestQueries <- r.FormValue("result") + "\n" + string(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"inline_message_id":"im_routed"}}`))
			return
		}
		if method == "editMessageText" && r.FormValue("inline_message_id") != "" {
			inlineEdits <- searchable
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			return
		}
		if chatID == "" {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var payload map[string]any
			if err := dec.Decode(&payload); err == nil {
				if n, ok := payload["chat_id"].(json.Number); ok {
					chatID = n.String()
				}
			}
		}
		if chatID == "-100888777666" {
			logBodies <- searchable
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":55,"chat":{"id":-100888777666,"type":"supergroup"}}}`))
	}))
	defer srv.Close()

	b := &gotgbot.Bot{
		Token: "123:TEST",
		User:  gotgbot.User{Id: botID, IsBot: true, FirstName: "ANAYA MUSIC", Username: "AnayaMusicBot"},
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{Timeout: 2 * time.Second},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL: srv.URL,
			},
		},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := &config.Config{
		LogGroupID: logGroupID,
		SupportURL: "https://t.me/AnayaSupport",
		UpdatesURL: "https://t.me/AnayaUpdates",
	}
	cfg.SetBotIdentity(botID, "ANAYA MUSIC", "AnayaMusicBot")

	guard := middleware.NewGuard(cfg, nil, logger)
	cmdDeps := commands.NewDeps(cfg, nil, nil, nil, nil, guard, logger)
	cbHandler := callbacks.NewHandler(cfg, nil, guard, nil, nil, nil, logger)

	disp := ext.NewDispatcher(&ext.DispatcherOpts{Logger: logger})
	Register(disp, cmdDeps, cbHandler)

	botUser := gotgbot.User{Id: botID, IsBot: true, FirstName: "ANAYA MUSIC"}
	actor := gotgbot.User{Id: 12345, FirstName: "Ajay", Username: "ajay"}

	// 1. Dispatch my_chat_member add update
	if err := disp.ProcessUpdate(b, &gotgbot.Update{
		UpdateId: 1,
		MyChatMember: &gotgbot.ChatMemberUpdated{
			Chat:          gotgbot.Chat{Id: -100111222, Title: "Anaya Lounge", Type: "supergroup"},
			From:          actor,
			Date:          1796275560,
			OldChatMember: gotgbot.ChatMemberLeft{User: botUser},
			NewChatMember: gotgbot.ChatMemberMember{User: botUser},
		},
	}, nil); err != nil {
		t.Fatalf("ProcessUpdate my_chat_member failed: %v", err)
	}

	select {
	case got := <-logBodies:
		if !strings.Contains(got, "ʙσᴛ ᴧᴅᴅєᴅ ᴛσ ɢʀσᴜᴘ") || !strings.Contains(got, "Anaya Lounge") {
			t.Fatalf("unexpected dispatched add log payload: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatched my_chat_member logger message")
	}

	// 2. Dispatch /start help PM command update
	if err := disp.ProcessUpdate(b, &gotgbot.Update{
		UpdateId: 2,
		Message: &gotgbot.Message{
			MessageId: 10,
			Text:      "/start help",
			Chat:      gotgbot.Chat{Id: 12345, FirstName: "Ajay", Type: "private"},
			From:      &actor,
		},
	}, nil); err != nil {
		t.Fatalf("ProcessUpdate /start help failed: %v", err)
	}

	select {
	case got := <-logBodies:
		if !strings.Contains(got, "sᴛᴧʀᴛ ʟσɢ") || !strings.Contains(got, "Ajay") {
			t.Fatalf("unexpected dispatched /start log payload: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatched /start logger message")
	}

	// 3. Dispatch GuestMessage from anonymous admin (@GroupAnonymousBot) -> must reach cmd.Guest.
	anonAdmin := gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}
	if err := disp.ProcessUpdate(b, &gotgbot.Update{
		UpdateId: 3,
		GuestMessage: &gotgbot.Message{
			MessageId:    11,
			GuestQueryId: "gq_anon_1",
			Text:         "@AnayaMusicBot",
			Chat:         gotgbot.Chat{Id: -100444555, Title: "Anon Group", Type: "supergroup"},
			From:         &anonAdmin,
		},
	}, nil); err != nil {
		t.Fatalf("ProcessUpdate guest_message failed: %v", err)
	}

	select {
	case got := <-guestQueries:
		if !strings.Contains(got, "gq_anon_1") || !strings.Contains(got, "Welcome To") {
			t.Fatalf("unexpected dispatched guest response: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dispatched guest_message answer")
	}

	// 4. Dispatch InlineMessageId callback (help:page:2) from a Guest card -> must edit inline message.
	if err := disp.ProcessUpdate(b, &gotgbot.Update{
		UpdateId: 4,
		CallbackQuery: &gotgbot.CallbackQuery{
			Id:              "cq_guest_1",
			From:            actor,
			InlineMessageId: "im_routed",
			Data:            "help:page:2",
		},
	}, nil); err != nil {
		t.Fatalf("ProcessUpdate inline callback failed: %v", err)
	}

	select {
	case got := <-inlineEdits:
		if !strings.Contains(got, "help:cat:") {
			t.Fatalf("expected help page buttons on inline callback edit, got: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for inline_message_id callback edit")
	}
}
