package keyboards

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
	"anayamusic/internal/database"
	"anayamusic/internal/music"
)

// PlayerPanelState holds values needed to render the Now-Playing Rich Message card.
type PlayerPanelState struct {
	ChatID      int64
	Track       *music.Track
	RequesterID int64
	Requester   string
	ElapsedSec  int
	Paused      bool
	Autoplay    bool
	LoopMode    database.LoopMode
	QueueLen    int
	Speed       float64
	ColorPhase  int
	ForceDevCb  bool
}

// NowPlayingRichMessage builds Screenshot 5's Now Playing panel using Bot API 10.1/10.3
// Rich Messages (embedded track thumbnail with fallback + blue linked title + <aside> pull-quote + controls).
func NowPlayingRichMessage(cfg *config.Config, st PlayerPanelState, thumbRef string) (gotgbot.InputRichMessage, []string, func()) {
	// PLAYER_VIDEO set in .env -> show that video instead of the YouTube thumbnail.
	if vm, vcleanup, ok := openPlayerVideo(cfg.PlayerVideo); ok {
		return gotgbot.InputRichMessage{
			Html:  buildNowPlayingHTML(cfg, st, playerVideoTag),
			Media: []gotgbot.InputRichMessageMedia{vm},
		}, nil, vcleanup
	}
	// Always use the source video thumbnail (YouTube artwork).
	mediaItem, usedRef, cleanup, ok := OpenRichPhotoResolved("thumb", thumbRef, "")
	var medias []gotgbot.InputRichMessageMedia
	var refs []string
	imgTag := ""
	if ok {
		medias = append(medias, mediaItem)
		refs = append(refs, usedRef)
		imgTag = `<img src="tg://photo?id=thumb"/>` + "\n"
	}

	return gotgbot.InputRichMessage{
		Html:  buildNowPlayingHTML(cfg, st, imgTag),
		Media: medias,
	}, refs, cleanup
}

// NowPlayingRichMessageByFileID builds the Now Playing panel using an already-uploaded Telegram file_id
// so progress/pause/autoplay refreshes never drop the track thumbnail.
func NowPlayingRichMessageByFileID(cfg *config.Config, st PlayerPanelState, fileID string) gotgbot.InputRichMessage {
	var medias []gotgbot.InputRichMessageMedia
	imgTag := ""
	if cfg.PlayerVideo != "" {
		if m, ok := playerVideoByFileID(fileID); ok {
			return gotgbot.InputRichMessage{
				Html:  buildNowPlayingHTML(cfg, st, playerVideoTag),
				Media: []gotgbot.InputRichMessageMedia{m},
			}
		}
	}
	if m, ok := OpenRichPhotoByFileID("thumb", fileID); ok {
		medias = append(medias, m)
		imgTag = `<img src="tg://photo?id=thumb"/>` + "\n"
	}
	return gotgbot.InputRichMessage{
		Html:  buildNowPlayingHTML(cfg, st, imgTag),
		Media: medias,
	}
}

const (
	playerVideoTag   = `<video src="tg://video?id=pvideo"></video>` + "\n"
	playerAnimPrefix = "anim:"
)

// PlayerVideoFileID encodes a Telegram file_id found in a sent card (video or animation)
// so later refreshes can re-embed it without re-uploading.
func PlayerVideoFileID(fileID string, isAnimation bool) string {
	if fileID == "" {
		return ""
	}
	if isAnimation {
		return playerAnimPrefix + fileID
	}
	return fileID
}

func playerVideoByFileID(fileID string) (gotgbot.InputRichMessageMedia, bool) {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return gotgbot.InputRichMessageMedia{}, false
	}
	if strings.HasPrefix(fileID, playerAnimPrefix) {
		return gotgbot.InputRichMessageMedia{
			Id:    "pvideo",
			Media: gotgbot.InputMediaAnimation{Media: gotgbot.InputFileByID(strings.TrimPrefix(fileID, playerAnimPrefix))},
		}, true
	}
	return gotgbot.InputRichMessageMedia{
		Id:    "pvideo",
		Media: gotgbot.InputMediaVideo{Media: gotgbot.InputFileByID(fileID)},
	}, true
}

var (
	playerVideoMu    sync.Mutex
	playerVideoURL   string
	playerVideoBytes []byte
)

// fetchPlayerVideoBytes downloads the PLAYER_VIDEO URL once (max 50 MB) and keeps it in memory.
func fetchPlayerVideoBytes(url string) ([]byte, error) {
	playerVideoMu.Lock()
	defer playerVideoMu.Unlock()
	if playerVideoURL == url && len(playerVideoBytes) > 0 {
		return playerVideoBytes, nil
	}
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14) ANAYAMUSIC/2.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("video HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return nil, err
	}
	if len(data) < 1024 {
		return nil, fmt.Errorf("video payload too small (%d bytes), not a direct mp4 link?", len(data))
	}
	if ct := http.DetectContentType(data); !strings.HasPrefix(ct, "video/") && !strings.Contains(ct, "octet-stream") {
		return nil, fmt.Errorf("url returned %s instead of a video, use a direct .mp4 link", ct)
	}
	playerVideoURL, playerVideoBytes = url, data
	return data, nil
}

// openPlayerVideo prepares the PLAYER_VIDEO media (HTTP(S) URL passed to Telegram, or a local file).
func openPlayerVideo(ref string) (gotgbot.InputRichMessageMedia, func(), bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gotgbot.InputRichMessageMedia{}, func() {}, false
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		data, err := fetchPlayerVideoBytes(ref)
		if err != nil {
			slog.Warn("PLAYER_VIDEO download failed, falling back to YouTube thumbnail", "url", ref, "error", err)
			return gotgbot.InputRichMessageMedia{}, func() {}, false
		}
		return gotgbot.InputRichMessageMedia{
			Id:    "pvideo",
			Media: gotgbot.InputMediaVideo{Media: gotgbot.InputFileByReader("video.mp4", bytes.NewReader(data)), SupportsStreaming: true},
		}, func() {}, true
	}
	f, err := openLocalAssetFile(ref)
	if err != nil {
		return gotgbot.InputRichMessageMedia{}, func() {}, false
	}
	return gotgbot.InputRichMessageMedia{
		Id:    "pvideo",
		Media: gotgbot.InputMediaVideo{Media: gotgbot.InputFileByReader(filepath.Base(ref), f), SupportsStreaming: true},
	}, func() { _ = f.Close() }, true
}

func buildNowPlayingHTML(cfg *config.Config, st PlayerPanelState, imgTag string) string {
	title := "Unknown Track"
	trackURL := ""
	dur := "0:00"
	if st.Track != nil {
		title = truncateRunes(st.Track.Title, 180)
		trackURL = st.Track.URL
		if st.Track.DurationText != "" {
			dur = st.Track.DurationText
		} else if st.Track.DurationSec > 0 {
			dur = music.FormatDuration(st.Track.DurationSec)
		}
	}

	titleHTML := fmt.Sprintf("<b>%s</b>", EscapeHTML(title))
	if trackURL != "" {
		titleHTML = fmt.Sprintf(`<a href="%s">%s</a>`, EscapeHTML(trackURL), EscapeHTML(title))
	}

	reqMention := MentionHTML(st.RequesterID, st.Requester)
	statusBadge := ""
	if st.Paused {
		statusBadge = " ⏸"
	}
	loopInfo := ""
	if st.LoopMode != "" && st.LoopMode != database.LoopOff {
		loopInfo = fmt.Sprintf("<br/>🔁 <u>ʟᴏᴏᴘ</u>: %s", SmallCaps(string(st.LoopMode)))
	}
	speedInfo := ""
	if st.Speed > 0 && st.Speed != 1.0 {
		speedInfo = fmt.Sprintf(" · ⚡ %.2fx", st.Speed)
	}
	queueInfo := ""
	if st.QueueLen > 0 {
		queueInfo = fmt.Sprintf("<br/>🎶 <u>ǫᴜᴇᴜᴇ</u>: %d", st.QueueLen)
	}

	richButtons := RichButtonsFromMarkup(NowPlayingMarkup(cfg, st), "")
	return fmt.Sprintf(
		"%s"+
			"<blockquote>\n"+
			"<p>%s%s</p>\n"+
			"</blockquote>\n"+
			"<aside>✦ <u>ᴅᴜʀᴀᴛɪᴏɴ</u>: %s ᴍɪɴ%s<br/>"+
			"✦ <u>ʀᴇǫᴜᴇsᴛᴇᴅ</u>: <i>%s</i>%s%s</aside>\n"+
			"%s",
		imgTag,
		titleHTML,
		statusBadge,
		EscapeHTML(dur),
		EscapeHTML(speedInfo),
		reqMention,
		loopInfo,
		queueInfo,
		richButtons,
	)
}

// NowPlayingCaption formats legacy fallback HTML caption matching Screenshot 5.
func NowPlayingCaption(cfg *config.Config, st PlayerPanelState) string {
	title := "Unknown Track"
	dur := "0:00"
	if st.Track != nil {
		title = truncateRunes(st.Track.Title, 180)
		if st.Track.DurationText != "" {
			dur = st.Track.DurationText
		} else if st.Track.DurationSec > 0 {
			dur = music.FormatDuration(st.Track.DurationSec)
		}
	}

	reqMention := MentionHTML(st.RequesterID, st.Requester)
	statusBadge := ""
	if st.Paused {
		statusBadge = " ⏸"
	}
	loopInfo := ""
	if st.LoopMode != "" && st.LoopMode != database.LoopOff {
		loopInfo = fmt.Sprintf("\n🔁 <u>ʟᴏᴏᴘ</u>: %s", SmallCaps(string(st.LoopMode)))
	}
	speedInfo := ""
	if st.Speed > 0 && st.Speed != 1.0 {
		speedInfo = fmt.Sprintf(" · ⚡ %.2fx", st.Speed)
	}

	return fmt.Sprintf(
		"<b>%s</b>%s\n\n"+
			"<blockquote>✦ <u>ᴅᴜʀᴀᴛɪᴏɴ</u>: %s ᴍɪɴ%s\n"+
			"✦ <u>ʀᴇǫᴜᴇsᴛᴇᴅ</u>: %s%s</blockquote>",
		EscapeHTML(title),
		statusBadge,
		EscapeHTML(dur),
		EscapeHTML(speedInfo),
		reqMention,
		loopInfo,
	)
}

// NowPlayingMarkup builds bold, live-color-cycling control buttons inside the player bubble:
// Waveform Progress + RESUME, PAUSE, SKIP, STOP, AUTOPLAY, and CLOSE.
func NowPlayingMarkup(cfg *config.Config, st PlayerPanelState) gotgbot.InlineKeyboardMarkup {
	totalSec := 0
	durStr := "0:00"
	if st.Track != nil {
		totalSec = st.Track.DurationSec
		if st.Track.DurationText != "" {
			durStr = st.Track.DurationText
		} else if totalSec > 0 {
			durStr = music.FormatDuration(totalSec)
		}
	}
	barLabel := fmt.Sprintf("%s %s", ProgressBar(st.ElapsedSec, totalSec), durStr)

	// Progress row: tapping copies the track link (copy icon on the right, like the reference bot).
	progressBtn := CallbackButton(barLabel, fmt.Sprintf("player:progress:%d", st.ChatID), "")
	if st.Track != nil && st.Track.URL != "" {
		progressBtn = CopyButton(barLabel, st.Track.URL, "")
	}

	autoplayLabel := "Autoplay: Off"
	if st.Autoplay {
		autoplayLabel = "Autoplay: On"
	}

	// Layout (Bot API 10.3 colored inline buttons):
	//   [ waveform progress ]
	//   [ ▷ ] [ ɪɪ ] [ ‣‣ɪ ] [ ▢ ] icon-only controls (primary)
	//   [ Autoplay: On/Off ]       success, full width
	//   [ Close ]                  danger, full width
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				progressBtn,
			},
			{
				CallbackButton("▷", "player:resume", StylePrimary),
				CallbackButton("ɪɪ", "player:pause", StylePrimary),
				CallbackButton("‣‣ɪ", "player:skip", StylePrimary),
				CallbackButton("▢", "player:stop", StylePrimary),
			},
			{
				CallbackButton(autoplayLabel, "player:autoplay", StyleSuccess),
			},
			{
				CallbackButton("Close", "player:close", StyleDanger),
			},
		},
	}
	return ApplyColorPhase(mk, st.ColorPhase)
}

// SearchRichMessage builds a Rich Search card with proportional track picker buttons inside the bubble.
func SearchRichMessage(cfg *config.Config, query string, tracks []music.Track) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	rows := make([][]string, 0, len(tracks))
	for i, tr := range tracks {
		rows = append(rows, []string{
			fmt.Sprintf("<code>%d</code>", i+1),
			EscapeHTML(tr.Title),
			"<code>" + EscapeHTML(tr.DurationText) + "</code>",
		})
	}
	table := RichCompactTableHTML([]string{"#", "Track", "Duration"}, rows, "Tap any track below to play or download")
	mk := SearchPickerMarkup(tracks)
	return RichCardWithButtons("🔍 Search Results: "+query, table, cfg.BotName(), mk), mk
}

// QueueItemView holds lightweight track summary data for QueueRichMessage without importing player.
type QueueItemView struct {
	Title        string
	DurationText string
}

// QueueRichMessage builds the /queue Rich Message card with proportional bold playback buttons inside the bubble.
func QueueRichMessage(
	cfg *config.Config,
	cur *music.Track,
	q []QueueItemView,
	paused bool,
	loop database.LoopMode,
	autoplay bool,
	speed float64,
	elapsedSec int,
) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	if cur == nil && len(q) == 0 {
		mk := gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{
					CallbackButton("Play Help", "help:cat:play:2", StylePrimary),
					CallbackButton("Commands", "help:page:2", StyleSuccess),
				},
				{
					CallbackButton("Close", "player:close", StyleDanger),
				},
			},
		}
		return RichCardWithButtons(
			"🎶 Playback Queue",
			"<blockquote><p>📭 <b>Queue is empty.</b> Use <code>/play &lt;song&gt;</code>!</p></blockquote>",
			cfg.BotName(),
			mk,
		), mk
	}

	var body string
	if cur != nil {
		state := "Playing"
		if paused {
			state = "Paused"
		}
		body += fmt.Sprintf(
			"<blockquote><p>▶ <b>Now (%s):</b> %s<br/>⏱ %s / %s · 🔁 Loop: <code>%s</code> · Autoplay: <code>%v</code> · Speed: <code>%.2fx</code></p></blockquote>\n",
			state,
			EscapeHTML(cur.Title),
			music.FormatDuration(elapsedSec),
			EscapeHTML(cur.DurationText),
			loop,
			autoplay,
			speed,
		)
	}
	if len(q) > 0 {
		limit := len(q)
		if limit > 15 {
			limit = 15
		}
		rows := make([][]string, 0, limit)
		for i := 0; i < limit; i++ {
			rows = append(rows, []string{
				fmt.Sprintf("<code>%d</code>", i+1),
				EscapeHTML(q[i].Title),
				"<code>" + EscapeHTML(q[i].DurationText) + "</code>",
			})
		}
		body += RichCompactTableHTML([]string{"#", "Track", "Duration"}, rows, "Up Next")
		if len(q) > limit {
			body += fmt.Sprintf("\n<p><i>...and %d more tracks queued</i></p>", len(q)-limit)
		}
	}

	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CallbackButton("▶", "player:resume", StylePrimary),
				CallbackButton("⏸", "player:pause", StylePrimary),
				CallbackButton("⏭", "player:skip", StylePrimary),
				CallbackButton("⏹", "player:stop", StylePrimary),
			},
			{
				CallbackButton("Autoplay", "player:autoplay", StyleSuccess),
				CallbackButton("Shuffle", "cmd:queue:shuffle", StyleSuccess),
			},
			{
				CallbackButton("Lyrics", "cmd:lyrics:now", StylePrimary),
				CallbackButton("Clear Queue", "cmd:queue:clear", StyleDanger),
			},
			{
				CallbackButton("Close", "player:close", StyleDanger),
			},
		},
	}
	return RichCardWithButtons("🎶 Playback Queue", body, cfg.BotName(), mk), mk
}

// SearchPickerMarkup renders clickable search result buttons for /search inside the bubble.
func SearchPickerMarkup(tracks []music.Track) gotgbot.InlineKeyboardMarkup {
	rows := make([][]gotgbot.InlineKeyboardButton, 0, len(tracks)+1)
	styles := []string{StylePrimary, StyleSuccess, StyleDanger}
	for i, tr := range tracks {
		dur := tr.DurationText
		if dur == "" {
			dur = music.FormatDuration(tr.DurationSec)
		}
		label := fmt.Sprintf("%d. %s [%s]", i+1, truncateRunes(tr.Title, 32), dur)
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			CallbackButton(label, "song:pick:"+tr.ID, styles[i%len(styles)]),
		})
	}
	rows = append(rows, []gotgbot.InlineKeyboardButton{
		CallbackButton("Queue", "cmd:queue:view", StylePrimary),
		CallbackButton("Commands", "help:page:2", StyleSuccess),
		CallbackButton("Close", "player:close", StyleDanger),
	})
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
