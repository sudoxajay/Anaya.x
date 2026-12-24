package keyboards

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"anayamusic/internal/config"
)

// AttachableRichMessage wraps InputRichMessage so local InputMedia files
// inside Media/Blocks are properly attached to gotgbot's multipart writer.
type AttachableRichMessage struct {
	gotgbot.InputRichMessage
}

// Attach implements gotgbot.Attach to serialize multipart files referenced by Media/Blocks.
func (a AttachableRichMessage) Attach(name string, w *multipart.Writer) error {
	for i, m := range a.Media {
		if att, ok := m.Media.(gotgbot.Attach); ok {
			key := fmt.Sprintf("%s_media_%d_%s", name, i, m.Id)
			if err := att.Attach(key, w); err != nil {
				return err
			}
		}
	}
	for i, blk := range a.Blocks {
		if att, ok := blk.(gotgbot.Attach); ok {
			key := fmt.Sprintf("%s_block_%d", name, i)
			if err := att.Attach(key, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// MarshalJSON delegates JSON encoding to the wrapped InputRichMessage after Attach populates attach:// values.
func (a AttachableRichMessage) MarshalJSON() ([]byte, error) {
	return json.Marshal(a.InputRichMessage)
}

func rewindInputFile(f gotgbot.InputFileOrString) {
	if fr, ok := f.(*gotgbot.FileReader); ok && fr != nil {
		if seeker, ok := fr.Data.(io.Seeker); ok {
			_, _ = seeker.Seek(0, io.SeekStart)
		}
	}
}

func rewindInputMedia(media any) {
	switch v := media.(type) {
	case gotgbot.InputMediaPhoto:
		rewindInputFile(v.Media)
	case *gotgbot.InputMediaPhoto:
		if v != nil {
			rewindInputFile(v.Media)
		}
	case gotgbot.InputMediaVideo:
		rewindInputFile(v.Media)
		rewindInputFile(v.Thumbnail)
	case *gotgbot.InputMediaVideo:
		if v != nil {
			rewindInputFile(v.Media)
			rewindInputFile(v.Thumbnail)
		}
	case gotgbot.InputMediaAnimation:
		rewindInputFile(v.Media)
		rewindInputFile(v.Thumbnail)
	case *gotgbot.InputMediaAnimation:
		if v != nil {
			rewindInputFile(v.Media)
			rewindInputFile(v.Thumbnail)
		}
	case gotgbot.InputMediaAudio:
		rewindInputFile(v.Media)
		rewindInputFile(v.Thumbnail)
	case *gotgbot.InputMediaAudio:
		if v != nil {
			rewindInputFile(v.Media)
			rewindInputFile(v.Thumbnail)
		}
	case gotgbot.InputMediaDocument:
		rewindInputFile(v.Media)
		rewindInputFile(v.Thumbnail)
	case *gotgbot.InputMediaDocument:
		if v != nil {
			rewindInputFile(v.Media)
			rewindInputFile(v.Thumbnail)
		}
	case gotgbot.InputMediaVoiceNote:
		rewindInputFile(v.Media)
	case *gotgbot.InputMediaVoiceNote:
		if v != nil {
			rewindInputFile(v.Media)
		}
	}
}

func rewindRichMediaReaders(rm gotgbot.InputRichMessage) {
	for _, m := range rm.Media {
		rewindInputMedia(m.Media)
	}
	for _, blk := range rm.Blocks {
		switch b := blk.(type) {
		case gotgbot.InputRichBlockPhoto:
			rewindInputMedia(b.Photo)
		case *gotgbot.InputRichBlockPhoto:
			if b != nil {
				rewindInputMedia(b.Photo)
			}
		case gotgbot.InputRichBlockVideo:
			rewindInputMedia(b.Video)
		case *gotgbot.InputRichBlockVideo:
			if b != nil {
				rewindInputMedia(b.Video)
			}
		case gotgbot.InputRichBlockAnimation:
			rewindInputMedia(b.Animation)
		case *gotgbot.InputRichBlockAnimation:
			if b != nil {
				rewindInputMedia(b.Animation)
			}
		case gotgbot.InputRichBlockAudio:
			rewindInputMedia(b.Audio)
		case *gotgbot.InputRichBlockAudio:
			if b != nil {
				rewindInputMedia(b.Audio)
			}
		case gotgbot.InputRichBlockDocument:
			rewindInputMedia(b.Document)
		case *gotgbot.InputRichBlockDocument:
			if b != nil {
				rewindInputMedia(b.Document)
			}
		case gotgbot.InputRichBlockVoiceNote:
			rewindInputMedia(b.VoiceNote)
		case *gotgbot.InputRichBlockVoiceNote:
			if b != nil {
				rewindInputMedia(b.VoiceNote)
			}
		}
	}
}

var (
	fileIDMu            sync.RWMutex
	fileIDCache         = make(map[string]string)
	fileIDCachePath     string
	imageByteMu         sync.RWMutex
	imageByteCache      = make(map[string][]byte)
	richHTTPClient      = &http.Client{Timeout: 6 * time.Second}
	richTagStripRe      = regexp.MustCompile(`<(/?)(h[1-6]|p|hr/?|footer|aside|details|summary|table|thead|tbody|tr|th|td|ul|ol|li|figure|figcaption|cite|img|video|audio|tg-[a-z-]+)[^>]*>`)
	richButtonRowRe     = regexp.MustCompile(`(?s)<tg-button-row[^>]*>.*?</tg-button-row>`)
	richInlineBtnTagRe  = regexp.MustCompile(`</?tg-button[^>]*>`)
	richDevButtonLinkRe = regexp.MustCompile(`<tg-button type="url"([^>]*)url="tg://user\?id=[^"]*"([^>]*)>(.*?)</tg-button>`)
	richButtonStyleAttr = regexp.MustCompile(`(<tg-button\b[^>]*?\bstyle=")(primary|success|danger)(")`)
)

// InitFileIDCache configures optional on-disk persistence for uploaded Telegram photo file_ids
// and loads any previously saved file_ids so Guest Mode cards include banner photos across restarts.
func InitFileIDCache(path string) {
	path = strings.TrimSpace(path)
	fileIDMu.Lock()
	fileIDCachePath = path
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var saved map[string]string
			if jsonErr := json.Unmarshal(data, &saved); jsonErr == nil {
				for k, v := range saved {
					k = strings.TrimSpace(k)
					v = strings.TrimSpace(v)
					if k != "" && v != "" {
						fileIDCache[k] = v
					}
				}
			}
		}
	}
	fileIDMu.Unlock()
}

// CachedFileID returns a previously uploaded Telegram file_id for mediaRef if known.
func CachedFileID(mediaRef string) (string, bool) {
	fileIDMu.RLock()
	defer fileIDMu.RUnlock()
	id, ok := fileIDCache[strings.TrimSpace(mediaRef)]
	return id, ok && id != ""
}

// ExtractPhotoFileIDs reads uploaded photo file_ids from a sent/edited Telegram RichMessage or standard Photo message.
func ExtractPhotoFileIDs(msg *gotgbot.Message) []string {
	if msg == nil {
		return nil
	}
	var photoIDs []string
	if msg.RichMessage != nil {
		msg.RichMessage.Walk(func(b gotgbot.RichBlock) bool {
			switch p := b.(type) {
			case gotgbot.RichBlockPhoto:
				if len(p.Photo) > 0 {
					photoIDs = append(photoIDs, p.Photo[len(p.Photo)-1].FileId)
				}
			case *gotgbot.RichBlockPhoto:
				if p != nil && len(p.Photo) > 0 {
					photoIDs = append(photoIDs, p.Photo[len(p.Photo)-1].FileId)
				}
			}
			return true
		}, nil)
	}
	if len(photoIDs) == 0 && len(msg.Photo) > 0 {
		photoIDs = append(photoIDs, msg.Photo[len(msg.Photo)-1].FileId)
	}
	return photoIDs
}

// ExtractVideoFileIDs reads uploaded video/animation file_ids from a sent/edited Telegram RichMessage or message.
// Animations are prefixed with PlayerVideoFileID(..., true) so callers reconstruct the matching media type.
func ExtractVideoFileIDs(msg *gotgbot.Message) []string {
	if msg == nil {
		return nil
	}
	var videoIDs []string
	if msg.RichMessage != nil {
		msg.RichMessage.Walk(func(b gotgbot.RichBlock) bool {
			switch v := b.(type) {
			case gotgbot.RichBlockVideo:
				if v.Video.FileId != "" {
					videoIDs = append(videoIDs, PlayerVideoFileID(v.Video.FileId, false))
				}
			case *gotgbot.RichBlockVideo:
				if v != nil && v.Video.FileId != "" {
					videoIDs = append(videoIDs, PlayerVideoFileID(v.Video.FileId, false))
				}
			case gotgbot.RichBlockAnimation:
				if v.Animation.FileId != "" {
					videoIDs = append(videoIDs, PlayerVideoFileID(v.Animation.FileId, true))
				}
			case *gotgbot.RichBlockAnimation:
				if v != nil && v.Animation.FileId != "" {
					videoIDs = append(videoIDs, PlayerVideoFileID(v.Animation.FileId, true))
				}
			}
			return true
		}, nil)
	}
	if len(videoIDs) == 0 {
		if msg.Video != nil && msg.Video.FileId != "" {
			videoIDs = append(videoIDs, PlayerVideoFileID(msg.Video.FileId, false))
		} else if msg.Animation != nil && msg.Animation.FileId != "" {
			videoIDs = append(videoIDs, PlayerVideoFileID(msg.Animation.FileId, true))
		}
	}
	return videoIDs
}

func rememberFileIDs(refs []string, msg *gotgbot.Message) {
	if len(refs) == 0 {
		return
	}
	photoIDs := ExtractPhotoFileIDs(msg)
	if len(photoIDs) == 0 {
		return
	}

	fileIDMu.Lock()
	for len(fileIDCache) > 250 {
		for k := range fileIDCache { // evict arbitrary entries instead of wiping every cached banner
			delete(fileIDCache, k)
			break
		}
	}
	changed := false
	for i := 0; i < len(refs) && i < len(photoIDs); i++ {
		if refs[i] != "" && photoIDs[i] != "" && fileIDCache[refs[i]] != photoIDs[i] {
			fileIDCache[refs[i]] = photoIDs[i]
			changed = true
		}
	}
	var snapshot []byte
	storePath := fileIDCachePath
	if changed && storePath != "" {
		snapshot, _ = json.Marshal(fileIDCache)
	}
	fileIDMu.Unlock()

	if len(snapshot) > 0 && storePath != "" {
		_ = os.MkdirAll(filepath.Dir(storePath), 0o755)
		tmp := storePath + ".tmp"
		if err := os.WriteFile(tmp, snapshot, 0o644); err == nil {
			if err := os.Rename(tmp, storePath); err != nil {
				_ = os.Remove(tmp)
			}
		}
	}
}

// OpenRichPhotoByFileID wraps a known Telegram photo file_id for InputRichMessageMedia.
func OpenRichPhotoByFileID(id, fileID string) (gotgbot.InputRichMessageMedia, bool) {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return gotgbot.InputRichMessageMedia{}, false
	}
	return gotgbot.InputRichMessageMedia{
		Id:    id,
		Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByID(fileID)},
	}, true
}

// OpenRichVideoByFileID wraps a known Telegram video or animation file_id for InputRichMessageMedia.
func OpenRichVideoByFileID(id, fileID string) (gotgbot.InputRichMessageMedia, bool) {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return gotgbot.InputRichMessageMedia{}, false
	}
	if strings.HasPrefix(fileID, playerAnimPrefix) {
		rawID := strings.TrimSpace(strings.TrimPrefix(fileID, playerAnimPrefix))
		if rawID == "" {
			return gotgbot.InputRichMessageMedia{}, false
		}
		return gotgbot.InputRichMessageMedia{
			Id:    id,
			Media: gotgbot.InputMediaAnimation{Media: gotgbot.InputFileByID(rawID)},
		}, true
	}
	return gotgbot.InputRichMessageMedia{
		Id:    id,
		Media: gotgbot.InputMediaVideo{Media: gotgbot.InputFileByID(fileID)},
	}, true
}

func inputFileByIDValue(f gotgbot.InputFileOrString) string {
	fr, ok := f.(*gotgbot.FileReader)
	if !ok || fr == nil || fr.Data != nil {
		return ""
	}
	raw, err := json.Marshal(fr)
	if err != nil {
		return ""
	}
	var val string
	if err := json.Unmarshal(raw, &val); err != nil {
		return ""
	}
	val = strings.TrimSpace(val)
	if val == "" || strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://") || strings.HasPrefix(val, "attach://") {
		return ""
	}
	return val
}

// OpenRichPhoto prepares an InputRichMessageMedia photo entry using cached file_id, URL download, or local file.
func OpenRichPhoto(id, mediaRef string) (gotgbot.InputRichMessageMedia, func(), bool) {
	return OpenRichPhotoWithFallback(id, mediaRef, "")
}

// OpenRichPhotoWithFallback opens mediaRef (downloading HTTP URLs reliably in Go with YouTube
// hqdefault fallback) and falls back to fallbackRef if mediaRef cannot be loaded.
func OpenRichPhotoWithFallback(id, mediaRef, fallbackRef string) (gotgbot.InputRichMessageMedia, func(), bool) {
	m, _, cleanup, ok := OpenRichPhotoResolved(id, mediaRef, fallbackRef)
	return m, cleanup, ok
}

// OpenRichPhotoResolved works like OpenRichPhotoWithFallback and also returns the actual reference
// selected (primary or fallback) so Telegram file_ids cache properly on fallback images too.
func OpenRichPhotoResolved(id, mediaRef, fallbackRef string) (gotgbot.InputRichMessageMedia, string, func(), bool) {
	if m, cleanup, ok := openSingleRichPhoto(id, mediaRef); ok {
		return m, strings.TrimSpace(mediaRef), cleanup, true
	}
	fb := strings.TrimSpace(fallbackRef)
	if fb != "" && fb != strings.TrimSpace(mediaRef) {
		if m, cleanup, ok := openSingleRichPhoto(id, fb); ok {
			return m, fb, cleanup, true
		}
	}
	return gotgbot.InputRichMessageMedia{}, "", func() {}, false
}

func openSingleRichPhoto(id, mediaRef string) (gotgbot.InputRichMessageMedia, func(), bool) {
	ref := strings.TrimSpace(mediaRef)
	if ref == "" {
		return gotgbot.InputRichMessageMedia{}, func() {}, false
	}
	if fid, ok := CachedFileID(ref); ok {
		return gotgbot.InputRichMessageMedia{
			Id:    id,
			Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByID(fid)},
		}, func() {}, true
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		data, filename, err := fetchRemoteImageBytes(ref)
		if err == nil && len(data) > 0 {
			return gotgbot.InputRichMessageMedia{
				Id:    id,
				Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByReader(filename, bytes.NewReader(data))},
			}, func() {}, true
		}
		slog.Warn("remote rich photo fetch failed, passing direct URL to Telegram", "id", id, "url", ref, "error", err)
		return gotgbot.InputRichMessageMedia{
			Id:    id,
			Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByURL(ref)},
		}, func() {}, true
	}
	f, err := openLocalAssetFile(ref)
	if err != nil {
		return gotgbot.InputRichMessageMedia{}, func() {}, false
	}
	return gotgbot.InputRichMessageMedia{
		Id:    id,
		Media: gotgbot.InputMediaPhoto{Media: gotgbot.InputFileByReader(filepath.Base(ref), f)},
	}, func() { _ = f.Close() }, true
}

func openLocalAssetFile(ref string) (*os.File, error) {
	if f, err := os.Open(ref); err == nil {
		return f, nil
	}
	if !filepath.IsAbs(ref) {
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			for _, base := range []string{exeDir, filepath.Dir(exeDir)} {
				if f, openErr := os.Open(filepath.Join(base, ref)); openErr == nil {
					return f, nil
				}
			}
		}
	}
	return nil, os.ErrNotExist
}

func fetchRemoteImageBytes(rawURL string) ([]byte, string, error) {
	imageByteMu.RLock()
	cached, ok := imageByteCache[rawURL]
	imageByteMu.RUnlock()
	if ok && len(cached) > 0 {
		return cached, "thumb.jpg", nil
	}

	candidates := []string{rawURL}
	if strings.Contains(rawURL, "i.ytimg.com/vi/") && !strings.Contains(rawURL, "hqdefault.jpg") {
		idx := strings.LastIndex(rawURL, "/")
		if idx > 0 {
			candidates = append(candidates, rawURL[:idx+1]+"hqdefault.jpg")
		}
	}

	var lastErr error
	for _, u := range candidates {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 14) ANAYAMUSIC/2.0")
		resp, err := richHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= http.StatusBadRequest {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("image HTTP %d", resp.StatusCode)
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
		_ = resp.Body.Close()
		if err != nil || len(data) < 512 {
			lastErr = fmt.Errorf("empty image payload (%d bytes)", len(data))
			continue
		}
		detected := http.DetectContentType(data)
		if !strings.HasPrefix(detected, "image/") {
			lastErr = fmt.Errorf("url returned %s instead of image", detected)
			continue
		}
		filename := "thumb.jpg"
		if detected == "image/png" || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "png") || strings.HasSuffix(strings.ToLower(u), ".png") {
			filename = "thumb.png"
		}
		imageByteMu.Lock()
		if len(imageByteCache) > 32 {
			imageByteCache = make(map[string][]byte)
		}
		imageByteCache[rawURL] = data
		imageByteMu.Unlock()
		return data, filename, nil
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return nil, "", lastErr
}

// RichCard builds a clean Telegram Bot API 10.1/10.3 RichMessage card with heading, body, and optional footer.
func RichCard(heading, bodyHTML, footer string) gotgbot.InputRichMessage {
	return RichCardWithButtons(heading, bodyHTML, footer, gotgbot.InlineKeyboardMarkup{})
}

// RichCardHTML builds a RichMessage card with a pre-formatted HTML heading (e.g. from FormatIconHeading).
func RichCardHTML(headingHTML, bodyHTML, footer string) gotgbot.InputRichMessage {
	return RichCardWithHTMLHeading(headingHTML, bodyHTML, footer, gotgbot.InlineKeyboardMarkup{})
}

// RichCardWithButtons builds a RichMessage card with proportional centered <tg-button-row>
// Rich Buttons embedded cleanly inside the bottom of the bubble.
func RichCardWithButtons(heading, bodyHTML, footer string, markup gotgbot.InlineKeyboardMarkup) gotgbot.InputRichMessage {
	headingHTML := ""
	if strings.TrimSpace(heading) != "" {
		headingHTML = EscapeHTML(heading)
	}
	return RichCardWithHTMLHeading(headingHTML, bodyHTML, footer, markup)
}

// RichCardWithHTMLHeading builds a RichMessage card with pre-escaped headingHTML (allowing <tg-emoji> icons)
// and proportional centered <tg-button-row> Rich Buttons embedded inside the bottom of the bubble.
func RichCardWithHTMLHeading(headingHTML, bodyHTML, footer string, markup gotgbot.InlineKeyboardMarkup) gotgbot.InputRichMessage {
	var sb strings.Builder
	if strings.TrimSpace(headingHTML) != "" {
		sb.WriteString("<h3>")
		sb.WriteString(headingHTML)
		sb.WriteString("</h3>\n")
	}
	sb.WriteString(bodyHTML)
	if strings.TrimSpace(footer) != "" {
		sb.WriteString("\n<footer>")
		sb.WriteString(EscapeHTML(footer))
		sb.WriteString("</footer>")
	}
	if len(markup.InlineKeyboard) > 0 {
		sb.WriteByte('\n')
		sb.WriteString(RichButtonsFromMarkup(markup, ""))
	}
	return gotgbot.InputRichMessage{Html: sb.String()}
}

// TrackNotFoundHTML is the compact quote message shown when a song cannot be fetched or downloaded.
const TrackNotFoundHTML = "♫ 𝐓𝐑𝐀𝐂𝐊 𝐍𝐎𝐓 𝐅𝐎𝐔𝐍𝐃<br/><br/>Seems like this one slipped away!<br/><br/>Try another track and let's keep the music going. ✦"

// VCInactiveHTML is the quote card shown when /end or /stop is used while nothing is streaming.
const VCInactiveHTML = "⊘ 𝐕𝐎𝐈𝐂𝐄 𝐂𝐇𝐀𝐓 𝐈𝐍𝐀𝐂𝐓𝐈𝐕𝐄<br/><br/>Nothing is streaming in the voice chat right now.<br/><br/>Use <code>/play &lt;song&gt;</code> to start the vibe! ✦"

// VCAlreadyEndedHTML is the quote card shown when stopping a voice chat that has already closed.
const VCAlreadyEndedHTML = "⊘ 𝐕𝐎𝐈𝐂𝐄 𝐂𝐇𝐀𝐓 𝐀𝐋𝐑𝐄𝐀𝐃𝐘 𝐄𝐍𝐃𝐄𝐃<br/><br/>This voice chat was already closed — queue &amp; state reset cleanly.<br/><br/>Start a fresh VC &amp; hit <code>/play</code> anytime! ✦"

// TrackNotFoundQuoteHTML renders the Track Not Found quote with active monochrome/premium icons.
func TrackNotFoundQuoteHTML(cfg *config.Config) string {
	return fmt.Sprintf("%s 𝐓𝐑𝐀𝐂𝐊 𝐍𝐎𝐓 𝐅𝐎𝐔𝐍𝐃<br/><br/>Seems like this one slipped away!<br/><br/>Try another track and let's keep the music going. %s", IconHTML(cfg, "notes"), IconHTML(cfg, "brand"))
}

// VCInactiveQuoteHTML renders the VC Inactive quote with active monochrome/premium icons.
func VCInactiveQuoteHTML(cfg *config.Config) string {
	return fmt.Sprintf("%s 𝐕𝐎𝐈𝐂𝐄 𝐂𝐇𝐀𝐓 𝐈𝐍𝐀𝐂𝐓𝐈𝐕𝐄<br/><br/>Nothing is streaming in the voice chat right now.<br/><br/>Use <code>/play &lt;song&gt;</code> to start the vibe! %s", IconHTML(cfg, "muted"), IconHTML(cfg, "brand"))
}

// VCAlreadyEndedQuoteHTML renders the VC Already Ended quote with active monochrome/premium icons.
func VCAlreadyEndedQuoteHTML(cfg *config.Config) string {
	return fmt.Sprintf("%s 𝐕𝐎𝐈𝐂𝐄 𝐂𝐇𝐀𝐓 𝐀𝐋𝐑𝐄𝐀𝐃𝐘 𝐄𝐍𝐃𝐄𝐃<br/><br/>This voice chat was already closed — queue &amp; state reset cleanly.<br/><br/>Start a fresh VC &amp; hit <code>/play</code> anytime! %s", IconHTML(cfg, "muted"), IconHTML(cfg, "brand"))
}

// RichQuoteWithButtons renders a compact blockquote message with proportional Rich Buttons inside the bubble.
func RichQuoteWithButtons(quoteHTML string, markup gotgbot.InlineKeyboardMarkup) gotgbot.InputRichMessage {
	body := "<blockquote><p>" + quoteHTML + "</p></blockquote>"
	if len(markup.InlineKeyboard) > 0 {
		body += "\n" + RichButtonsFromMarkup(markup, "")
	}
	return gotgbot.InputRichMessage{Html: body}
}

// DefaultActionMarkup returns clean, proportional navigation/close buttons for Rich Cards.
func DefaultActionMarkup() gotgbot.InlineKeyboardMarkup {
	return DefaultActionMarkupFor(nil)
}

// DefaultActionMarkupFor returns DefaultActionMarkup with optional custom button emoji icons.
func DefaultActionMarkupFor(cfg *config.Config) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:1", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
}

// PlaybackActionMarkup returns clean quick playback buttons for queue/playback command replies.
func PlaybackActionMarkup() gotgbot.InlineKeyboardMarkup {
	return PlaybackActionMarkupFor(nil)
}

// PlaybackActionMarkupFor returns PlaybackActionMarkup with optional custom button emoji icons.
func PlaybackActionMarkupFor(cfg *config.Config) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CallbackButtonWithIcon(cfg, "btn_queue", "Queue", "cmd:queue:view", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:2", StyleSuccess),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
}

// CycleRichButtonsHTML shifts all primary/success/danger <tg-button> styles in htmlStr
// by phase steps so embedded bubble buttons cycle smoothly across Red/Blue/Green without colliding.
func CycleRichButtonsHTML(htmlStr string, phase int) string {
	p := ((phase % len(colorCycle)) + len(colorCycle)) % len(colorCycle)
	if p == 0 || !ContainsRichButtons(htmlStr) {
		return htmlStr
	}
	return richButtonStyleAttr.ReplaceAllStringFunc(htmlStr, func(m string) string {
		parts := richButtonStyleAttr.FindStringSubmatch(m)
		if len(parts) != 4 {
			return m
		}
		return parts[1] + ShiftButtonStyle(parts[2], p) + parts[3]
	})
}

// PingRichCard builds the /ping telemetry Rich Message card with embedded bubble buttons.
func PingRichCard(botName string, tgLatency time.Duration, mongoStatus string, dbLatency time.Duration, apiOK, vcReady bool, uptime time.Duration, goroutines int) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return PingRichCardFor(nil, botName, tgLatency, mongoStatus, dbLatency, apiOK, vcReady, uptime, goroutines)
}

// PingRichCardFor builds the /ping telemetry Rich Message card using cfg's icon/emoji settings.
func PingRichCardFor(cfg *config.Config, botName string, tgLatency time.Duration, mongoStatus string, dbLatency time.Duration, apiOK, vcReady bool, uptime time.Duration, goroutines int) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	apiStatus := IconText(cfg, "ok") + " Online"
	if !apiOK {
		apiStatus = IconText(cfg, "bolt") + " Online (Standby)"
	}
	vcStatus := IconText(cfg, "ok") + " Ready (Voice)"
	if !vcReady {
		vcStatus = IconText(cfg, "warn") + " Session Pending"
	}

	table := RichCompactTableHTML(
		[]string{"Component", "Status / Metric"},
		[][]string{
			{IconHTML(cfg, "bolt") + " Telegram API", "<code>" + EscapeHTML(tgLatency.String()) + "</code>"},
			{IconHTML(cfg, "db") + " MongoDB", "<code>" + EscapeHTML(mongoStatus+" ("+dbLatency.String()+")") + "</code>"},
			{IconHTML(cfg, "music") + " Music Engine", "<code>" + EscapeHTML(apiStatus) + "</code>"},
			{IconHTML(cfg, "speaker") + " Voice Engine", "<code>" + EscapeHTML(vcStatus) + "</code>"},
			{IconHTML(cfg, "time") + " Uptime", "<code>" + EscapeHTML(uptime.String()) + "</code>"},
			{IconHTML(cfg, "cpu") + " Goroutines", fmt.Sprintf("<code>%d</code>", goroutines)},
		},
		"Live Service Health",
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CallbackButtonWithIcon(cfg, "btn_refresh", "Refresh Ping", "cmd:ping", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_stats", "Live Stats", "cmd:stats", StyleSuccess),
			},
			{
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:1", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
	return RichCardWithHTMLHeading(FormatIconHeading(cfg, "ping", botName+" Pong!"), table, botName, mk), mk
}

// StatsRichCard builds the /stats telemetry Rich Message card with embedded bubble buttons.
func StatsRichCard(botName string, users, chats, plays int64, activeVCs int, gbanned, blChats int64, ramMB float64) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return StatsRichCardFor(nil, botName, users, chats, plays, activeVCs, gbanned, blChats, ramMB)
}

// StatsRichCardFor builds the /stats telemetry Rich Message card using cfg's icon/emoji settings.
func StatsRichCardFor(cfg *config.Config, botName string, users, chats, plays int64, activeVCs int, gbanned, blChats int64, ramMB float64) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	table := RichCompactTableHTML(
		[]string{"Metric", "Value"},
		[][]string{
			{IconHTML(cfg, "users") + " Users", fmt.Sprintf("<code>%d</code>", users)},
			{IconHTML(cfg, "chat") + " Groups", fmt.Sprintf("<code>%d</code>", chats)},
			{IconHTML(cfg, "notes") + " Total Plays", fmt.Sprintf("<code>%d</code>", plays)},
			{IconHTML(cfg, "speaker") + " Active VCs", fmt.Sprintf("<code>%d</code>", activeVCs)},
			{IconHTML(cfg, "ban") + " GBanned Users", fmt.Sprintf("<code>%d</code>", gbanned)},
			{IconHTML(cfg, "error") + " Blacklisted Chats", fmt.Sprintf("<code>%d</code>", blChats)},
			{IconHTML(cfg, "cpu") + " Go Heap", fmt.Sprintf("<code>%.2f MB</code>", ramMB)},
		},
		"Persistent MongoDB & Runtime Stats",
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CallbackButtonWithIcon(cfg, "btn_refresh", "Refresh Stats", "cmd:stats", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_ping", "Ping Check", "cmd:ping", StyleSuccess),
			},
			{
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:1", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
	return RichCardWithHTMLHeading(FormatIconHeading(cfg, "stats", botName+" — Live Stats"), table, botName, mk), mk
}

// IDRichCard builds the /id Rich Message card with Copy & navigation buttons inside the bubble.
func IDRichCard(botName string, userID, chatID, repliedID int64) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return IDRichCardFor(nil, botName, userID, chatID, repliedID)
}

// IDRichCardFor builds the /id Rich Message card using cfg's icon/emoji settings.
func IDRichCardFor(cfg *config.Config, botName string, userID, chatID, repliedID int64) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	rows := [][]string{
		{IconHTML(cfg, "user") + " Your User ID", fmt.Sprintf("<code>%d</code>", userID)},
		{IconHTML(cfg, "chat") + " Chat ID", fmt.Sprintf("<code>%d</code>", chatID)},
	}
	if repliedID > 0 {
		rows = append(rows, []string{IconHTML(cfg, "reply") + " Replied User ID", fmt.Sprintf("<code>%d</code>", repliedID)})
	}
	table := RichCompactTableHTML([]string{"Entity", "ID"}, rows, "")
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CopyButtonWithIcon(cfg, "btn_copy", "Copy User ID", fmt.Sprintf("%d", userID), StylePrimary),
				CopyButtonWithIcon(cfg, "btn_copy", "Copy Chat ID", fmt.Sprintf("%d", chatID), StyleSuccess),
			},
			{
				CallbackButtonWithIcon(cfg, "btn_profile", "Profile", "cmd:info", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:2", StyleSuccess),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
	return RichCardWithHTMLHeading(FormatIconHeading(cfg, "id", "Telegram Identifiers"), table, botName, mk), mk
}

// InfoRichCard builds the /info user profile Rich Message card with buttons inside the bubble.
func InfoRichCard(botName string, userID int64, firstName, username, role string) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return InfoRichCardFor(nil, botName, userID, firstName, username, role)
}

// InfoRichCardFor builds the /info user profile Rich Message card using cfg's icon/emoji settings.
func InfoRichCardFor(cfg *config.Config, botName string, userID int64, firstName, username, role string) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	uname := "N/A"
	if strings.TrimSpace(username) != "" {
		uname = "@" + strings.TrimPrefix(username, "@")
	}
	table := RichCompactTableHTML(
		[]string{"Field", "Details"},
		[][]string{
			{IconHTML(cfg, "id") + " User ID", fmt.Sprintf("<code>%d</code>", userID)},
			{IconHTML(cfg, "name") + " Name", MentionHTML(userID, firstName)},
			{IconHTML(cfg, "link") + " Username", "<code>" + EscapeHTML(uname) + "</code>"},
			{IconHTML(cfg, "shield") + " Bot Role", "<code>" + EscapeHTML(role) + "</code>"},
		},
		"",
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				CopyButtonWithIcon(cfg, "btn_copy", "Copy User ID", fmt.Sprintf("%d", userID), StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_id", "Show IDs", "cmd:id", StyleSuccess),
			},
			{
				CallbackButtonWithIcon(cfg, "btn_help", "Commands", "help:page:2", StylePrimary),
				CallbackButtonWithIcon(cfg, "btn_close", "Close", "player:close", StyleDanger),
			},
		},
	}
	return RichCardWithHTMLHeading(FormatIconHeading(cfg, "user", "User Profile"), table, botName, mk), mk
}

// LyricsRichCard builds the /lyrics Rich Message card using clean expandable blockquote + bubble buttons.
func LyricsRichCard(botName, title, artist, lyricsBody string) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	return LyricsRichCardFor(nil, botName, title, artist, lyricsBody)
}

// LyricsRichCardFor builds the /lyrics Rich Message card using cfg's icon/emoji settings.
func LyricsRichCardFor(cfg *config.Config, botName, title, artist, lyricsBody string) (gotgbot.InputRichMessage, gotgbot.InlineKeyboardMarkup) {
	if len(lyricsBody) > 12000 {
		lyricsBody = lyricsBody[:12000] + "\n..."
	}
	heading := title
	if strings.TrimSpace(artist) != "" {
		heading += " — " + artist
	}
	body := fmt.Sprintf(
		"<blockquote expandable>\n<p>%s</p>\n</blockquote>",
		strings.ReplaceAll(EscapeHTML(lyricsBody), "\n", "<br/>"),
	)
	mk := PlaybackActionMarkupFor(cfg)
	return RichCardWithHTMLHeading(FormatIconHeading(cfg, "lyrics", heading), body, botName+" • Lyrics", mk), mk
}

// RichTableHTML generates a <table bordered striped> HTML block for Rich Messages.
func RichTableHTML(headers []string, rows [][]string, caption string) string {
	return renderRichTableHTML(headers, rows, caption, false)
}

// RichCompactTableHTML generates a Bot API 10.3 <table bordered striped compact> HTML block.
func RichCompactTableHTML(headers []string, rows [][]string, caption string) string {
	return renderRichTableHTML(headers, rows, caption, true)
}

func renderRichTableHTML(headers []string, rows [][]string, caption string, compact bool) string {
	var sb strings.Builder
	if compact {
		sb.WriteString("<table bordered striped compact>\n")
	} else {
		sb.WriteString("<table bordered striped>\n")
	}
	if strings.TrimSpace(caption) != "" {
		sb.WriteString("<caption>")
		sb.WriteString(EscapeHTML(caption))
		sb.WriteString("</caption>\n")
	}
	if len(headers) > 0 {
		sb.WriteString("<tr>\n")
		for _, h := range headers {
			sb.WriteString("<th>")
			sb.WriteString(EscapeHTML(h))
			sb.WriteString("</th>\n")
		}
		sb.WriteString("</tr>\n")
	}
	for _, row := range rows {
		sb.WriteString("<tr>\n")
		for _, cell := range row {
			sb.WriteString("<td>")
			sb.WriteString(cell)
			sb.WriteString("</td>\n")
		}
		sb.WriteString("</tr>\n")
	}
	sb.WriteString("</table>")
	return sb.String()
}

// RichLinkButton renders a Bot API 10.3 borderless inline callback link (<tg-button type="callback_data" style="link">)
// suitable for embedding inside paragraphs, <details>, and compact tables alongside ReplyMarkup buttons.
func RichLinkButton(label, data string) string {
	return fmt.Sprintf(`<tg-button type="callback_data" style="link" data="%s">%s</tg-button>`, EscapeHTML(data), EscapeHTML(label))
}

// ContainsRichButtonRows reports whether rich HTML already embeds full <tg-button-row> block rows.
func ContainsRichButtonRows(htmlStr string) bool {
	return strings.Contains(htmlStr, "<tg-button-row")
}

// ContainsRichButtons reports whether rich HTML contains any Bot API 10.3 <tg-button> tags.
func ContainsRichButtons(htmlStr string) bool {
	return strings.Contains(htmlStr, "<tg-button")
}

// RichButtonsFromMarkup converts an InlineKeyboardMarkup into Bot API 10.3
// <tg-button-row> / <tg-button> Rich HTML tags embedded directly inside RichMessage.
func RichButtonsFromMarkup(markup gotgbot.InlineKeyboardMarkup, align string) string {
	if len(markup.InlineKeyboard) == 0 {
		return ""
	}
	var sb strings.Builder
	rowOpen := "<tg-button-row>\n"
	if align == "left" || align == "center" || align == "right" {
		rowOpen = fmt.Sprintf(`<tg-button-row align="%s">`+"\n", align)
	}

	for _, row := range markup.InlineKeyboard {
		if len(row) == 0 {
			continue
		}
		limit := len(row)
		if limit > 8 {
			limit = 8
		}
		sb.WriteString(rowOpen)
		for _, btn := range row[:limit] {
			sb.WriteString(renderRichButtonTag(btn))
			sb.WriteByte('\n')
		}
		sb.WriteString("</tg-button-row>\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

func renderRichButtonTag(btn gotgbot.InlineKeyboardButton) string {
	styleAttr := ""
	switch btn.Style {
	case StylePrimary, StyleSuccess, StyleDanger:
		styleAttr = fmt.Sprintf(` style="%s"`, btn.Style)
	case "link":
		if btn.CallbackData != "" {
			styleAttr = ` style="link"`
		}
	}

	labelHTML := EscapeHTML(btn.Text)
	if id := strings.TrimSpace(btn.IconCustomEmojiId); IsValidCustomEmojiID(id) {
		alt := LookupAltByEmojiID(id)
		emojiHTML := fmt.Sprintf(`<tg-emoji emoji-id="%s">%s</tg-emoji>`, id, EscapeHTML(alt))
		if isIconOnlyButtonText(btn.Text) {
			labelHTML = emojiHTML
		} else {
			labelHTML = emojiHTML + " " + labelHTML
		}
	}

	var tag string
	switch {
	case btn.Url != "":
		tag = fmt.Sprintf(`<tg-button type="url"%s url="%s">%s</tg-button>`, styleAttr, EscapeHTML(btn.Url), labelHTML)
	case btn.CallbackData != "":
		tag = fmt.Sprintf(`<tg-button type="callback_data"%s data="%s">%s</tg-button>`, styleAttr, EscapeHTML(btn.CallbackData), labelHTML)
	case btn.CopyText != nil && btn.CopyText.Text != "":
		tag = fmt.Sprintf(`<tg-button type="copy_text"%s text="%s">%s</tg-button>`, styleAttr, EscapeHTML(btn.CopyText.Text), labelHTML)
	case btn.WebApp != nil && btn.WebApp.Url != "":
		tag = fmt.Sprintf(`<tg-button type="web_app"%s url="%s">%s</tg-button>`, styleAttr, EscapeHTML(btn.WebApp.Url), labelHTML)
	case btn.SwitchInlineQuery != nil:
		tag = fmt.Sprintf(`<tg-button type="switch_inline_query"%s query="%s">%s</tg-button>`, styleAttr, EscapeHTML(*btn.SwitchInlineQuery), labelHTML)
	case btn.SwitchInlineQueryCurrentChat != nil:
		tag = fmt.Sprintf(`<tg-button type="switch_inline_query_current_chat"%s query="%s">%s</tg-button>`, styleAttr, EscapeHTML(*btn.SwitchInlineQueryCurrentChat), labelHTML)
	default:
		tag = fmt.Sprintf(`<tg-button type="disabled"%s>%s</tg-button>`, styleAttr, labelHTML)
	}
	return tag
}

// SendRich sends a Telegram Bot API 10.1/10.3 Rich Message, preferring embedded <tg-button-row>
// Rich Buttons when present, caching uploaded file_ids, and falling back smoothly to ReplyMarkup / HTML.
func SendRich(
	b *gotgbot.Bot,
	chatID int64,
	rm gotgbot.InputRichMessage,
	mediaRefs []string,
	replyToID int64,
	markup *gotgbot.InlineKeyboardMarkup,
) (*gotgbot.Message, error) {
	hasRowBtns := ContainsRichButtonRows(rm.Html)
	hasAnyRichBtns := ContainsRichButtons(rm.Html)
	opts := &gotgbot.SendRichMessageOpts{}
	if replyToID > 0 {
		opts.ReplyParameters = &gotgbot.ReplyParameters{MessageId: replyToID}
	}
	if !hasRowBtns && markup != nil && len(markup.InlineKeyboard) > 0 {
		opts.ReplyMarkup = *markup
	}
	if len(rm.Media) > 0 || len(rm.Blocks) > 0 {
		opts.RequestOpts = &gotgbot.RequestOpts{
			Timeout: 35 * time.Second,
			OverrideParams: map[string]any{
				"rich_message": AttachableRichMessage{InputRichMessage: rm},
			},
		}
	}

	msg, err := b.SendRichMessage(chatID, rm, opts)
	if err == nil {
		rememberFileIDs(mediaRefs, msg)
		return msg, nil
	}
	if RetryAfterSeconds(err) > 0 || IsMessageGoneError(err) {
		return nil, err
	}

	if ShouldFallbackCustomEmoji(err, rm.Html) {
		cleanRM := rm
		cleanRM.Html = StripCustomEmojiHTML(rm.Html)
		if markup != nil && len(markup.InlineKeyboard) > 0 {
			safeMK := StripButtonCustomEmojiIDs(*markup)
			if !hasRowBtns {
				opts.ReplyMarkup = safeMK
			}
			markup = &safeMK
		}
		rewindRichMediaReaders(cleanRM)
		if len(cleanRM.Media) > 0 || len(cleanRM.Blocks) > 0 {
			opts.RequestOpts.OverrideParams["rich_message"] = AttachableRichMessage{InputRichMessage: cleanRM}
		}
		msgClean, errClean := b.SendRichMessage(chatID, cleanRM, opts)
		if errClean == nil {
			rememberFileIDs(mediaRefs, msgClean)
			return msgClean, nil
		}
		if RetryAfterSeconds(errClean) > 0 || IsMessageGoneError(errClean) {
			return nil, errClean
		}
		err = errClean
		rm = cleanRM
	}

	if isButtonUserError(err) {
		safeRM := rm
		safeRM.Html = replaceRichDevURLWithCallback(rm.Html)
		if markup != nil && len(markup.InlineKeyboard) > 0 {
			safe := replaceDevURLWithCallback(*markup)
			if !hasRowBtns {
				opts.ReplyMarkup = safe
			}
			markup = &safe
		}
		rewindRichMediaReaders(safeRM)
		if len(safeRM.Media) > 0 || len(safeRM.Blocks) > 0 {
			opts.RequestOpts.OverrideParams["rich_message"] = AttachableRichMessage{InputRichMessage: safeRM}
		}
		msg2, err2 := b.SendRichMessage(chatID, safeRM, opts)
		if err2 == nil {
			rememberFileIDs(mediaRefs, msg2)
			return msg2, nil
		}
		if RetryAfterSeconds(err2) > 0 || IsMessageGoneError(err2) {
			return nil, err2
		}
		err = err2
		rm = safeRM
	}

	if !hasRowBtns && markup != nil && len(markup.InlineKeyboard) > 0 && isButtonStyleError(err) {
		plainMK := StripButtonStyles(*markup)
		opts.ReplyMarkup = plainMK
		markup = &plainMK
		rewindRichMediaReaders(rm)
		if len(rm.Media) > 0 || len(rm.Blocks) > 0 {
			opts.RequestOpts.OverrideParams["rich_message"] = AttachableRichMessage{InputRichMessage: rm}
		}
		msgStyle, errStyle := b.SendRichMessage(chatID, rm, opts)
		if errStyle == nil {
			rememberFileIDs(mediaRefs, msgStyle)
			return msgStyle, nil
		}
		if RetryAfterSeconds(errStyle) > 0 || IsMessageGoneError(errStyle) {
			return nil, errStyle
		}
		err = errStyle
	}

	// Retry without embedded media while preserving inline links / rich buttons
	if len(rm.Media) > 0 && rm.Html != "" {
		slog.Warn("sendRichMessage with embedded media failed, retrying without media", "chat_id", chatID, "error", err)
		stripped := stripRichMediaTags(rm.Html)
		noMediaRM := gotgbot.InputRichMessage{Html: stripped}
		optsNoMedia := &gotgbot.SendRichMessageOpts{
			ReplyParameters: opts.ReplyParameters,
			ReplyMarkup:     opts.ReplyMarkup,
		}
		msg3, err3 := b.SendRichMessage(chatID, noMediaRM, optsNoMedia)
		if err3 == nil {
			return msg3, nil
		}
		if RetryAfterSeconds(err3) > 0 || IsMessageGoneError(err3) {
			return nil, err3
		}
	}

	// Retry RichMessage without <tg-button*> wrapper tags if ReplyMarkup fallback is needed
	if hasAnyRichBtns && rm.Html != "" {
		noBtnRM := gotgbot.InputRichMessage{
			Html:  stripRichButtonTags(stripRichMediaTags(rm.Html)),
			IsRtl: rm.IsRtl,
		}
		optsFallback := &gotgbot.SendRichMessageOpts{
			ReplyParameters: opts.ReplyParameters,
		}
		if markup != nil && len(markup.InlineKeyboard) > 0 {
			optsFallback.ReplyMarkup = replaceDevURLWithCallback(*markup)
		}
		msg4, err4 := b.SendRichMessage(chatID, noBtnRM, optsFallback)
		if err4 == nil {
			return msg4, nil
		}
		if RetryAfterSeconds(err4) > 0 || IsMessageGoneError(err4) {
			return nil, err4
		}
	}

	// Final compatibility fallback to standard SendMessage HTML
	fallbackOpts := &gotgbot.SendMessageOpts{
		ParseMode:       "HTML",
		ReplyParameters: opts.ReplyParameters,
	}
	if markup != nil && len(markup.InlineKeyboard) > 0 {
		fallbackOpts.ReplyMarkup = replaceDevURLWithCallback(*markup)
	}
	plainHTML := richHTMLToLegacyHTML(rm.Html)
	if strings.TrimSpace(plainHTML) == "" {
		plainHTML = IconText(nil, "brand")
	}
	return b.SendMessage(chatID, plainHTML, fallbackOpts)
}

// EditRich updates an existing message with a Rich Message & Rich Buttons, capturing uploaded file_ids and falling back smoothly.
func EditRich(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	mediaRefs ...string,
) error {
	_, err := EditRichResult(b, msg, rm, markup, mediaRefs...)
	return err
}

// EditRichResult works like EditRich and returns the updated Telegram Message when available.
func EditRichResult(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	mediaRefs ...string,
) (*gotgbot.Message, error) {
	return editRichResult(b, msg, rm, markup, true, mediaRefs...)
}

// EditRichPreserveMedia edits msg like EditRichResult, but never strips embedded media
// if Telegram rejects media during an edit (used by background button color animations).
func EditRichPreserveMedia(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	mediaRefs ...string,
) (*gotgbot.Message, error) {
	return editRichResult(b, msg, rm, markup, false, mediaRefs...)
}

// EditReplyMarkup updates only msg's attached inline keyboard without touching
// RichMessage text/HTML so <tg-emoji> tags in message bodies remain intact during refreshes.
func EditReplyMarkup(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	markup gotgbot.InlineKeyboardMarkup,
) error {
	if b == nil || msg == nil || len(markup.InlineKeyboard) == 0 {
		return nil
	}
	_, _, err := msg.EditReplyMarkup(b, &gotgbot.EditMessageReplyMarkupOpts{
		ReplyMarkup: markup,
	})
	if err == nil || strings.Contains(err.Error(), "message is not modified") {
		return nil
	}
	if RetryAfterSeconds(err) > 0 || IsMessageGoneError(err) || IsEditSupersededError(err) {
		return err
	}

	curMK := markup
	if ShouldFallbackCustomEmoji(err, "") {
		curMK = StripButtonCustomEmojiIDs(curMK)
		if _, _, cleanErr := msg.EditReplyMarkup(b, &gotgbot.EditMessageReplyMarkupOpts{
			ReplyMarkup: curMK,
		}); cleanErr == nil || strings.Contains(cleanErr.Error(), "message is not modified") {
			return nil
		} else if RetryAfterSeconds(cleanErr) > 0 || IsMessageGoneError(cleanErr) || IsEditSupersededError(cleanErr) {
			return cleanErr
		} else {
			err = cleanErr
		}
	}

	if isButtonUserError(err) {
		curMK = replaceDevURLWithCallback(curMK)
		if _, _, err2 := msg.EditReplyMarkup(b, &gotgbot.EditMessageReplyMarkupOpts{
			ReplyMarkup: curMK,
		}); err2 == nil || strings.Contains(err2.Error(), "message is not modified") {
			return nil
		} else if RetryAfterSeconds(err2) > 0 || IsMessageGoneError(err2) || IsEditSupersededError(err2) {
			return err2
		} else {
			err = err2
		}
	}

	if isButtonStyleError(err) {
		curMK = StripButtonStyles(curMK)
		if _, _, err3 := msg.EditReplyMarkup(b, &gotgbot.EditMessageReplyMarkupOpts{
			ReplyMarkup: curMK,
		}); err3 == nil || strings.Contains(err3.Error(), "message is not modified") {
			return nil
		} else {
			return err3
		}
	}
	return err
}

func isButtonStyleError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return (strings.Contains(low, "button_") && strings.Contains(low, "style")) ||
		strings.Contains(low, `unknown field "style"`)
}

func editRichResult(
	b *gotgbot.Bot,
	msg gotgbot.MaybeInaccessibleMessage,
	rm gotgbot.InputRichMessage,
	markup gotgbot.InlineKeyboardMarkup,
	allowMediaStrip bool,
	mediaRefs ...string,
) (*gotgbot.Message, error) {
	if msg == nil {
		return nil, nil
	}
	hasRowBtns := ContainsRichButtonRows(rm.Html)
	hasAnyRichBtns := ContainsRichButtons(rm.Html)
	opts := &gotgbot.EditMessageTextOpts{
		RichMessage: &rm,
	}
	if !hasRowBtns && len(markup.InlineKeyboard) > 0 {
		opts.ReplyMarkup = markup
	}
	if len(rm.Media) > 0 || len(rm.Blocks) > 0 {
		opts.RequestOpts = &gotgbot.RequestOpts{
			Timeout: 35 * time.Second,
			OverrideParams: map[string]any{
				"rich_message": AttachableRichMessage{InputRichMessage: rm},
			},
		}
	}

	editedMsg, _, err := msg.EditText(b, opts)
	if err == nil {
		rememberFileIDs(mediaRefs, editedMsg)
		return editedMsg, nil
	}
	if strings.Contains(err.Error(), "message is not modified") {
		return editedMsg, nil
	}
	if RetryAfterSeconds(err) > 0 || IsMessageGoneError(err) || IsEditSupersededError(err) {
		return nil, err
	}

	if ShouldFallbackCustomEmoji(err, rm.Html) {
		rm.Html = StripCustomEmojiHTML(rm.Html)
		markup = StripButtonCustomEmojiIDs(markup)
		opts.RichMessage = &rm
		if !hasRowBtns && len(markup.InlineKeyboard) > 0 {
			opts.ReplyMarkup = markup
		}
		rewindRichMediaReaders(rm)
		if len(rm.Media) > 0 || len(rm.Blocks) > 0 {
			opts.RequestOpts.OverrideParams["rich_message"] = AttachableRichMessage{InputRichMessage: rm}
		}
		if editedClean, _, cleanErr := msg.EditText(b, opts); cleanErr == nil {
			rememberFileIDs(mediaRefs, editedClean)
			return editedClean, nil
		} else if strings.Contains(cleanErr.Error(), "message is not modified") {
			return editedClean, nil
		} else if RetryAfterSeconds(cleanErr) > 0 || IsMessageGoneError(cleanErr) || IsEditSupersededError(cleanErr) {
			return nil, cleanErr
		} else {
			err = cleanErr
		}
	}

	if isButtonUserError(err) {
		rm.Html = replaceRichDevURLWithCallback(rm.Html)
		markup = replaceDevURLWithCallback(markup)
		opts.RichMessage = &rm
		if !hasRowBtns && len(markup.InlineKeyboard) > 0 {
			opts.ReplyMarkup = markup
		}
		rewindRichMediaReaders(rm)
		if len(rm.Media) > 0 || len(rm.Blocks) > 0 {
			opts.RequestOpts.OverrideParams["rich_message"] = AttachableRichMessage{InputRichMessage: rm}
		}
		if edited2, _, err2 := msg.EditText(b, opts); err2 == nil {
			rememberFileIDs(mediaRefs, edited2)
			return edited2, nil
		} else if RetryAfterSeconds(err2) > 0 || IsMessageGoneError(err2) || IsEditSupersededError(err2) {
			return nil, err2
		}
	}

	if !allowMediaStrip && len(rm.Media) > 0 {
		return nil, err
	}

	// Retry editing rich text without media while preserving inline links / rich buttons
	if len(rm.Media) > 0 && rm.Html != "" {
		slog.Warn("editRichResult with embedded media failed, retrying without media", "chat_id", msg.GetChat().Id, "msg_id", msg.GetMessageId(), "error", err)
		noMediaRM := gotgbot.InputRichMessage{Html: stripRichMediaTags(rm.Html)}
		edited3, _, err3 := msg.EditText(b, &gotgbot.EditMessageTextOpts{
			RichMessage: &noMediaRM,
			ReplyMarkup: opts.ReplyMarkup,
		})
		if err3 == nil || strings.Contains(err3.Error(), "message is not modified") {
			return edited3, nil
		}
		if RetryAfterSeconds(err3) > 0 || IsMessageGoneError(err3) || IsEditSupersededError(err3) {
			return nil, err3
		}
	}

	// Retry RichMessage without <tg-button*> tags + standard ReplyMarkup fallback
	if hasAnyRichBtns && rm.Html != "" {
		noBtnRM := gotgbot.InputRichMessage{Html: stripRichButtonTags(stripRichMediaTags(rm.Html))}
		edited4, _, err4 := msg.EditText(b, &gotgbot.EditMessageTextOpts{
			RichMessage: &noBtnRM,
			ReplyMarkup: replaceDevURLWithCallback(markup),
		})
		if err4 == nil || strings.Contains(err4.Error(), "message is not modified") {
			return edited4, nil
		}
		if RetryAfterSeconds(err4) > 0 || IsMessageGoneError(err4) || IsEditSupersededError(err4) {
			return nil, err4
		}
	}

	// Fallback for legacy photo-caption or text messages
	safeMarkup := replaceDevURLWithCallback(markup)
	legacy := richHTMLToLegacyHTML(rm.Html)
	editedCap, _, capErr := msg.EditCaption(b, &gotgbot.EditMessageCaptionOpts{
		Caption:     truncateRunes(legacy, 1020),
		ParseMode:   "HTML",
		ReplyMarkup: safeMarkup,
	})
	if capErr == nil || strings.Contains(capErr.Error(), "message is not modified") {
		return editedCap, nil
	}
	if RetryAfterSeconds(capErr) > 0 || IsMessageGoneError(capErr) || IsEditSupersededError(capErr) {
		return nil, capErr
	}
	editedTxt, _, txtErr := msg.EditText(b, &gotgbot.EditMessageTextOpts{
		Text:        truncateRunes(legacy, 4090),
		ParseMode:   "HTML",
		ReplyMarkup: safeMarkup,
	})
	if txtErr != nil && strings.Contains(txtErr.Error(), "message is not modified") {
		return editedTxt, nil
	}
	return editedTxt, txtErr
}

func stripRichMediaTags(raw string) string {
	reImg := regexp.MustCompile(`(?s)<figure>.*?</figure>|<img[^>]*/?>(?:</img>)?`)
	return strings.TrimSpace(reImg.ReplaceAllString(raw, ""))
}

func stripRichButtonTags(raw string) string {
	out := richButtonRowRe.ReplaceAllString(raw, "")
	out = richInlineBtnTagRe.ReplaceAllString(out, "")
	return strings.TrimSpace(out)
}

func replaceRichDevURLWithCallback(raw string) string {
	return richDevButtonLinkRe.ReplaceAllString(raw, `<tg-button type="callback_data"$1data="dev:info"$2>$3</tg-button>`)
}

func richHTMLToLegacyHTML(raw string) string {
	out := stripRichButtonTags(stripRichMediaTags(raw))
	out = strings.ReplaceAll(out, "<br/>", "\n")
	out = strings.ReplaceAll(out, "<br>", "\n")
	out = strings.ReplaceAll(out, "</tr>", "\n")
	out = strings.ReplaceAll(out, "</th>", " | ")
	out = strings.ReplaceAll(out, "</td>", " | ")
	out = strings.ReplaceAll(out, "<li>", "• ")
	out = strings.ReplaceAll(out, "</li>", "\n")
	out = strings.ReplaceAll(out, "<aside>", "<blockquote>")
	out = strings.ReplaceAll(out, "</aside>", "</blockquote>\n")
	out = strings.ReplaceAll(out, "<h1>", "<b>")
	out = strings.ReplaceAll(out, "</h1>", "</b>\n")
	out = strings.ReplaceAll(out, "<h2>", "<b>")
	out = strings.ReplaceAll(out, "</h2>", "</b>\n")
	out = strings.ReplaceAll(out, "<h3>", "<b>")
	out = strings.ReplaceAll(out, "</h3>", "</b>\n")
	out = strings.ReplaceAll(out, "</p>", "\n")
	out = strings.ReplaceAll(out, "<cite>", "\n")
	out = strings.ReplaceAll(out, "</cite>", "\n")
	out = strings.ReplaceAll(out, "<footer>", "\n<i>")
	out = strings.ReplaceAll(out, "</footer>", "</i>")
	out = strings.ReplaceAll(out, "</summary>", "</b>\n")
	out = strings.ReplaceAll(out, "<summary>", "<b>")
	out = strings.ReplaceAll(out, "<hr/>", "\n━━━━━━━━━━━━━━━━━━\n")
	out = richTagStripRe.ReplaceAllString(out, "")
	return strings.TrimSpace(out)
}
