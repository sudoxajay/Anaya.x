package music

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// RiteshClient wraps the documented Ritesh API (https://api.riteshyt.in).
type RiteshClient struct {
	baseURL        string
	apiKey         string
	httpClient     *http.Client
	downloadClient *http.Client
	cooldown       cooldownTracker
}

// NewRiteshClient creates a Ritesh API client with dedicated timeouts and pooled keep-alive transport.
func NewRiteshClient(baseURL, apiKey string, httpTimeout, downloadTimeout time.Duration) *RiteshClient {
	return &RiteshClient{
		baseURL:        strings.TrimRight(baseURL, "/"),
		apiKey:         strings.TrimSpace(apiKey),
		httpClient:     newMusicHTTPClient(httpTimeout),
		downloadClient: newMusicHTTPClient(downloadTimeout),
	}
}

// Enabled reports whether a base URL and API key are configured.
func (c *RiteshClient) Enabled() bool {
	return c != nil && c.baseURL != "" && c.apiKey != ""
}

// Health calls GET /health on Ritesh API.
func (c *RiteshClient) Health(ctx context.Context) error {
	if c == nil || c.baseURL == "" {
		return errors.New("ritesh base URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ritesh health status %d", resp.StatusCode)
	}
	return nil
}

// Search calls GET /search?q={query}&limit={limit}&api_key={api_key}.
func (c *RiteshClient) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	if !c.Enabled() {
		return nil, errors.New("ritesh API key not configured")
	}
	if err := c.cooldown.check("ritesh"); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 20 {
		limit = 5
	}

	u, err := url.Parse(c.baseURL + "/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("api_key", c.apiKey)
	u.RawQuery = q.Encode()

	var payload struct {
		Result []struct {
			Type       string `json:"type"`
			ID         string `json:"id"`
			Title      string `json:"title"`
			Duration   string `json:"duration"`
			Link       string `json:"link"`
			Thumbnails []struct {
				URL string `json:"url"`
			} `json:"thumbnails"`
			Channel struct {
				Name string `json:"name"`
			} `json:"channel"`
		} `json:"result"`
	}

	if err := c.getJSON(ctx, u.String(), &payload); err != nil {
		return nil, err
	}
	if len(payload.Result) == 0 {
		return nil, errors.New("ritesh search returned no results")
	}

	tracks := make([]Track, 0, len(payload.Result))
	for _, item := range payload.Result {
		if item.ID == "" && item.Title == "" {
			continue
		}
		thumb := ""
		if len(item.Thumbnails) > 0 {
			thumb = item.Thumbnails[0].URL
		}
		durSec := ParseDuration(item.Duration)
		durText := item.Duration
		if durText == "" && durSec > 0 {
			durText = FormatDuration(durSec)
		}
		link := item.Link
		if link == "" && item.ID != "" {
			link = "https://www.youtube.com/watch?v=" + item.ID
		}
		tracks = append(tracks, Track{
			ID:           item.ID,
			Title:        item.Title,
			Artist:       item.Channel.Name,
			DurationSec:  durSec,
			DurationText: durText,
			Thumbnail:    thumb,
			URL:          link,
			Source:       "ritesh",
			Platform:     "youtube",
		})
	}
	if len(tracks) == 0 {
		return nil, errors.New("ritesh search returned empty track entries")
	}
	return tracks, nil
}

// Details calls GET /details?link={link_or_id}&api_key={api_key}.
func (c *RiteshClient) Details(ctx context.Context, linkOrID string) (*Track, error) {
	if !c.Enabled() {
		return nil, errors.New("ritesh API key not configured")
	}
	if err := c.cooldown.check("ritesh"); err != nil {
		return nil, err
	}

	u, err := url.Parse(c.baseURL + "/details")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("link", linkOrID)
	q.Set("api_key", c.apiKey)
	u.RawQuery = q.Encode()

	var payload struct {
		Title       string `json:"title"`
		DurationMin string `json:"duration_min"`
		DurationSec int    `json:"duration_sec"`
		Thumbnail   string `json:"thumbnail"`
		VidID       string `json:"vidid"`
		Link        string `json:"link"`
	}
	if err := c.getJSON(ctx, u.String(), &payload); err != nil {
		return nil, err
	}
	if payload.VidID == "" && payload.Title == "" {
		return nil, errors.New("ritesh details returned empty payload")
	}
	durText := payload.DurationMin
	if durText == "" && payload.DurationSec > 0 {
		durText = FormatDuration(payload.DurationSec)
	}
	return &Track{
		ID:           payload.VidID,
		Title:        payload.Title,
		DurationSec:  payload.DurationSec,
		DurationText: durText,
		Thumbnail:    payload.Thumbnail,
		URL:          payload.Link,
		Source:       "ritesh",
		Platform:     "youtube",
	}, nil
}

// Playlist calls GET /playlist?link={playlist_url_or_id}&limit={limit}&api_key={api_key}.
func (c *RiteshClient) Playlist(ctx context.Context, linkOrID string, limit int) ([]Track, error) {
	if !c.Enabled() {
		return nil, errors.New("ritesh API key not configured")
	}
	if err := c.cooldown.check("ritesh"); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}

	u, err := url.Parse(c.baseURL + "/playlist")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("link", linkOrID)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("api_key", c.apiKey)
	u.RawQuery = q.Encode()

	var payload struct {
		Videos []struct {
			VidID       string          `json:"vidid"`
			Title       string          `json:"title"`
			Artist      string          `json:"artist"`
			Author      string          `json:"author"`
			Channel     json.RawMessage `json:"channel"`
			DurationMin string          `json:"duration_min"`
			DurationSec int             `json:"duration_sec"`
			Thumbnail   string          `json:"thumbnail"`
		} `json:"videos"`
	}
	if err := c.getJSON(ctx, u.String(), &payload); err != nil {
		return nil, err
	}
	if len(payload.Videos) == 0 {
		return nil, errors.New("ritesh playlist returned no tracks")
	}
	tracks := make([]Track, 0, len(payload.Videos))
	for _, v := range payload.Videos {
		durText := v.DurationMin
		if durText == "" {
			durText = FormatDuration(v.DurationSec)
		}
		tracks = append(tracks, Track{
			ID:           v.VidID,
			Title:        v.Title,
			Artist:       extractRiteshChannelName(v.Channel, v.Author, v.Artist),
			DurationSec:  v.DurationSec,
			DurationText: durText,
			Thumbnail:    v.Thumbnail,
			URL:          "https://www.youtube.com/watch?v=" + v.VidID,
			Source:       "ritesh",
			Platform:     "youtube",
		})
	}
	return tracks, nil
}

func extractRiteshChannelName(raw json.RawMessage, author, artist string) string {
	for _, candidate := range []string{artist, author} {
		if s := strings.TrimSpace(candidate); s != "" {
			return s
		}
	}
	if len(raw) == 0 {
		return ""
	}
	var asStr string
	if err := json.Unmarshal(raw, &asStr); err == nil && strings.TrimSpace(asStr) != "" {
		return strings.TrimSpace(asStr)
	}
	var asObj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &asObj); err == nil && strings.TrimSpace(asObj.Name) != "" {
		return strings.TrimSpace(asObj.Name)
	}
	return ""
}

// ExtractPlatform calls GET /api/platform/extract?url={platform_url}&api_key={api_key}.
func (c *RiteshClient) ExtractPlatform(ctx context.Context, targetURL string) (*Track, error) {
	if !c.Enabled() {
		return nil, errors.New("ritesh API key not configured")
	}
	if err := c.cooldown.check("ritesh"); err != nil {
		return nil, err
	}

	u, err := url.Parse(c.baseURL + "/api/platform/extract")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("url", targetURL)
	q.Set("api_key", c.apiKey)
	u.RawQuery = q.Encode()

	var payload struct {
		Success     bool   `json:"success"`
		Platform    string `json:"platform"`
		ID          string `json:"id"`
		Title       string `json:"title"`
		Thumbnail   string `json:"thumbnail"`
		Duration    int    `json:"duration"`
		MediaType   string `json:"media_type"`
		DownloadURL string `json:"download_url"`
	}
	if err := c.getJSON(ctx, u.String(), &payload); err != nil {
		return nil, err
	}
	if !payload.Success || payload.DownloadURL == "" {
		return nil, errors.New("ritesh platform extract returned unsuccessful response")
	}
	dlURL := payload.DownloadURL
	if strings.HasPrefix(dlURL, "/") {
		dlURL = c.baseURL + dlURL
		if !strings.Contains(dlURL, "api_key=") {
			sep := "?"
			if strings.Contains(dlURL, "?") {
				sep = "&"
			}
			dlURL += sep + "api_key=" + url.QueryEscape(c.apiKey)
		}
	}
	return &Track{
		ID:           payload.ID,
		Title:        payload.Title,
		DurationSec:  payload.Duration,
		DurationText: FormatDuration(payload.Duration),
		Thumbnail:    payload.Thumbnail,
		URL:          targetURL,
		DirectURL:    dlURL,
		Source:       "ritesh",
		Platform:     payload.Platform,
		IsVideo:      strings.EqualFold(payload.MediaType, "video"),
	}, nil
}

// DownloadURL builds Ritesh's documented GET /download URL.
func (c *RiteshClient) DownloadURL(query string, isVideo bool) string {
	u, _ := url.Parse(c.baseURL + "/download")
	q := u.Query()
	q.Set("query", query)
	if isVideo {
		q.Set("dl_type", "video")
		q.Set("quality", "360")
	} else {
		q.Set("dl_type", "audio")
	}
	q.Set("api_key", c.apiKey)
	u.RawQuery = q.Encode()
	return u.String()
}

// MusicBotPlayURL builds Ritesh's documented GET /api/musicbot/play/{vidid}?api_key={api_key}.
func (c *RiteshClient) MusicBotPlayURL(vidID string) string {
	return fmt.Sprintf("%s/api/musicbot/play/%s?api_key=%s", c.baseURL, url.PathEscape(vidID), url.QueryEscape(c.apiKey))
}

// DownloadToFile streams media from Ritesh API directly to destDir.
func (c *RiteshClient) DownloadToFile(ctx context.Context, track *Track, isVideo bool, destDir string) (string, error) {
	if !c.Enabled() {
		return "", errors.New("ritesh API key not configured")
	}
	if err := c.cooldown.check("ritesh"); err != nil {
		return "", err
	}
	if track == nil {
		return "", errors.New("nil track")
	}

	ext := ".mp3"
	if isVideo {
		ext = ".mp4"
	}
	fileID := sanitizeFilename(track.ID)
	if fileID == "" {
		fileID = fmt.Sprintf("track_%d", time.Now().UnixNano())
	}
	destPath := filepath.Join(destDir, fileID+ext)

	candidates := make([]string, 0, 3)
	if track.DirectURL != "" {
		candidates = append(candidates, track.DirectURL)
	}
	if !isVideo && track.ID != "" && ytIDRegex.MatchString(track.ID) {
		candidates = append(candidates, c.MusicBotPlayURL(track.ID))
	}
	query := track.ID
	if query == "" {
		query = track.URL
	}
	if query == "" {
		query = track.Title
	}
	candidates = append(candidates, c.DownloadURL(query, isVideo))

	return downloadFromCandidates(ctx, c.downloadClient, candidates, destPath, "ritesh", &c.cooldown)
}

func (c *RiteshClient) getJSON(ctx context.Context, endpoint string, dst any) error {
	body, err := fetchAPIBody(ctx, c.httpClient, endpoint, "ritesh", &c.cooldown)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

// YukiClient integrates the documented Yuki Music API endpoints:
// - Primary stream: https://music.yukiapi.site/stream/{VIDEO_ID}?key={YOUR_KEY}&type=audio|video
// - Backup stream:  https://play.yukiapi.site/stream/{VIDEO_ID}?key={YOUR_KEY}&type=audio
// - Search:         https://music.yukiapi.site/api/search?q={QUERY}&key={YOUR_KEY}
// - Lyrics:         https://music.yukiapi.site/lyrics?title={TITLE}&artist={ARTIST}&key={YOUR_KEY} (or ?q={QUERY})
// - Info:           https://music.yukiapi.site/info/{VIDEO_ID}?key={YOUR_KEY}
type YukiClient struct {
	primaryURL     string
	backupURL      string
	apiKey         string
	httpClient     *http.Client
	downloadClient *http.Client
	cooldown       cooldownTracker
}

// NewYukiClient initializes a Yuki Music API client with pooled keep-alive transport.
func NewYukiClient(primaryURL, backupURL, apiKey string, httpTimeout, downloadTimeout time.Duration) *YukiClient {
	return &YukiClient{
		primaryURL:     strings.TrimRight(primaryURL, "/"),
		backupURL:      strings.TrimRight(backupURL, "/"),
		apiKey:         strings.TrimSpace(apiKey),
		httpClient:     newMusicHTTPClient(httpTimeout),
		downloadClient: newMusicHTTPClient(downloadTimeout),
	}
}

// Enabled reports whether Yuki primary URL and API key are configured.
func (c *YukiClient) Enabled() bool {
	return c != nil && c.primaryURL != "" && c.apiKey != ""
}

func (c *YukiClient) baseURLs() []string {
	if c.backupURL != "" && c.backupURL != c.primaryURL {
		return []string{c.primaryURL, c.backupURL}
	}
	return []string{c.primaryURL}
}

// Health verifies Yuki API availability across primary and backup base URLs.
func (c *YukiClient) Health(ctx context.Context) error {
	if !c.Enabled() {
		return errors.New("yuki API key not configured")
	}
	if err := c.cooldown.check("yuki"); err != nil {
		return err
	}

	var lastErr error
	for _, base := range c.baseURLs() {
		err := c.healthOne(ctx, base)
		if err == nil {
			return nil
		}
		lastErr = err
		var rl *RateLimitError
		if errors.As(err, &rl) {
			return err
		}
	}
	return lastErr
}

func (c *YukiClient) healthOne(ctx context.Context, base string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "AnayaMusicBot-Go/1.0")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		retry := parseRetryAfter(resp.Header.Get("Retry-After"))
		c.cooldown.mark(retry)
		return &RateLimitError{Provider: "yuki", RetryAfter: retry}
	}
	if resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("yuki health status %d", resp.StatusCode)
	}

	// Some Yuki deployments do not expose /health; verify /api/search responds normally.
	u, err := url.Parse(base + "/api/search")
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("q", "music")
	q.Set("key", c.apiKey)
	u.RawQuery = q.Encode()
	_, err = fetchAPIBody(ctx, c.httpClient, u.String(), "yuki", &c.cooldown)
	return err
}

// Search calls GET /api/search?q={QUERY}&key={YOUR_KEY} with backup base URL failover.
func (c *YukiClient) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	if !c.Enabled() {
		return nil, errors.New("yuki API key not configured")
	}
	if err := c.cooldown.check("yuki"); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}

	q := url.Values{}
	q.Set("q", query)
	rawBytes, err := c.getBytesWithFailover(ctx, "/api/search", q)
	if err != nil {
		return nil, err
	}

	tracks, err := parseYukiSearchPayload(rawBytes)
	if err != nil {
		return nil, err
	}
	if len(tracks) > limit {
		tracks = tracks[:limit]
	}
	return tracks, nil
}

// Info calls GET /info/{VIDEO_ID}?key={YOUR_KEY} with backup base URL failover.
func (c *YukiClient) Info(ctx context.Context, videoID string) (*Track, error) {
	if !c.Enabled() {
		return nil, errors.New("yuki API key not configured")
	}
	if err := c.cooldown.check("yuki"); err != nil {
		return nil, err
	}

	rawBytes, err := c.getBytesWithFailover(ctx, "/info/"+url.PathEscape(videoID), nil)
	if err != nil {
		return nil, err
	}

	var obj map[string]any
	if err := json.Unmarshal(rawBytes, &obj); err != nil {
		return nil, fmt.Errorf("yuki info decode: %w", err)
	}
	if dataMap, ok := obj["data"].(map[string]any); ok {
		obj = dataMap
	}
	tr := mapToYukiTrack(obj)
	if tr.ID == "" {
		tr.ID = videoID
	}
	if tr.URL == "" && tr.ID != "" {
		tr.URL = "https://www.youtube.com/watch?v=" + tr.ID
	}
	if tr.Title == "" {
		return nil, errors.New("yuki info returned empty title")
	}
	return &tr, nil
}

// Lyrics calls GET /lyrics?title={TITLE}&artist={ARTIST}&key={YOUR_KEY} or ?q={QUERY}&key={YOUR_KEY}
// with backup base URL failover.
func (c *YukiClient) Lyrics(ctx context.Context, query, title, artist string) (*LyricsResult, error) {
	if !c.Enabled() {
		return nil, errors.New("yuki API key not configured")
	}
	if err := c.cooldown.check("yuki"); err != nil {
		return nil, err
	}

	q := url.Values{}
	if title != "" {
		q.Set("title", title)
		if artist != "" {
			q.Set("artist", artist)
		}
	} else {
		q.Set("q", query)
	}

	rawBytes, err := c.getBytesWithFailover(ctx, "/lyrics", q)
	if err != nil {
		return nil, err
	}

	var obj map[string]any
	if err := json.Unmarshal(rawBytes, &obj); err != nil {
		return nil, fmt.Errorf("yuki lyrics decode: %w", err)
	}
	if dataMap, ok := obj["data"].(map[string]any); ok {
		obj = dataMap
	}

	lyricsText := firstString(obj, "synced_lyrics", "syncedLyrics", "lyrics", "plain_lyrics", "plainLyrics", "text")
	if lyricsText == "" {
		return nil, errors.New("no lyrics found for this track")
	}
	synced := firstString(obj, "synced_lyrics", "syncedLyrics") != ""
	resTitle := firstString(obj, "title", "track", "name")
	if resTitle == "" {
		resTitle = title
		if resTitle == "" {
			resTitle = query
		}
	}
	resArtist := firstString(obj, "artist", "author")
	if resArtist == "" {
		resArtist = artist
	}
	return &LyricsResult{
		Title:  resTitle,
		Artist: resArtist,
		Lyrics: lyricsText,
		Synced: synced,
	}, nil
}

// PrimaryStreamURL builds https://music.yukiapi.site/stream/{VIDEO_ID}?key={KEY}&type=audio|video.
func (c *YukiClient) PrimaryStreamURL(videoID string, isVideo bool, itag string) string {
	return buildYukiStreamURL(c.primaryURL, videoID, c.apiKey, isVideo, itag)
}

// BackupAudioStreamURL builds https://play.yukiapi.site/stream/{VIDEO_ID}?key={KEY}&type=audio.
func (c *YukiClient) BackupAudioStreamURL(videoID, itag string) string {
	return buildYukiStreamURL(c.backupURL, videoID, c.apiKey, false, itag)
}

func buildYukiStreamURL(base, videoID, apiKey string, isVideo bool, itag string) string {
	u, _ := url.Parse(fmt.Sprintf("%s/stream/%s", strings.TrimRight(base, "/"), url.PathEscape(videoID)))
	q := u.Query()
	q.Set("key", apiKey)
	if isVideo {
		q.Set("type", "video")
	} else {
		q.Set("type", "audio")
	}
	if itag != "" {
		q.Set("itag", itag)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// DownloadToFile downloads audio or video from Yuki primary stream, failing over to play.yukiapi.site for audio.
func (c *YukiClient) DownloadToFile(ctx context.Context, track *Track, isVideo bool, destDir string) (string, error) {
	if !c.Enabled() {
		return "", errors.New("yuki API key not configured")
	}
	if err := c.cooldown.check("yuki"); err != nil {
		return "", err
	}
	if track == nil || track.ID == "" {
		return "", errors.New("yuki stream requires a video ID")
	}

	ext := ".mp3"
	if isVideo {
		ext = ".mp4"
	}
	fileID := sanitizeFilename(track.ID)
	destPath := filepath.Join(destDir, fileID+"_yuki"+ext)

	endpoints := []string{c.PrimaryStreamURL(track.ID, isVideo, "")}
	if !isVideo && c.backupURL != "" {
		endpoints = append(endpoints, c.BackupAudioStreamURL(track.ID, ""))
	}

	return downloadFromCandidates(ctx, c.downloadClient, endpoints, destPath, "yuki", &c.cooldown)
}

func (c *YukiClient) getBytesWithFailover(ctx context.Context, path string, params url.Values) ([]byte, error) {
	var lastErr error
	for _, base := range c.baseURLs() {
		u, err := url.Parse(base + path)
		if err != nil {
			lastErr = err
			continue
		}
		q := url.Values{}
		for k, vals := range params {
			for _, v := range vals {
				q.Add(k, v)
			}
		}
		q.Set("key", c.apiKey)
		u.RawQuery = q.Encode()

		body, err := fetchAPIBody(ctx, c.httpClient, u.String(), "yuki", &c.cooldown)
		if err == nil {
			return body, nil
		}
		lastErr = err
		var rl *RateLimitError
		if errors.As(err, &rl) {
			return nil, err
		}
	}
	return nil, lastErr
}

func parseYukiSearchPayload(raw []byte) ([]Track, error) {
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err == nil {
		return mapsToYukiTracks(arr)
	}

	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("yuki search decode: %w", err)
	}
	for _, key := range []string{"results", "result", "tracks", "items", "data", "videos"} {
		if rawList, ok := obj[key].([]any); ok {
			maps := make([]map[string]any, 0, len(rawList))
			for _, elem := range rawList {
				if m, ok := elem.(map[string]any); ok {
					maps = append(maps, m)
				}
			}
			return mapsToYukiTracks(maps)
		}
	}
	return nil, errors.New("yuki search returned empty results")
}

func mapsToYukiTracks(items []map[string]any) ([]Track, error) {
	tracks := make([]Track, 0, len(items))
	for _, item := range items {
		tr := mapToYukiTrack(item)
		if tr.ID == "" && tr.Title == "" {
			continue
		}
		tracks = append(tracks, tr)
	}
	if len(tracks) == 0 {
		return nil, errors.New("yuki search returned no valid tracks")
	}
	return tracks, nil
}

func mapToYukiTrack(m map[string]any) Track {
	id := firstString(m, "id", "video_id", "videoId", "vidid")
	title := firstString(m, "title", "name")
	artist := firstString(m, "artist", "channel", "author", "uploader")
	if artist == "" {
		if ch, ok := m["channel"].(map[string]any); ok {
			artist = firstString(ch, "name", "title")
		}
	}
	thumb := firstString(m, "thumbnail", "thumb", "artwork")
	if thumb == "" {
		if thumbs, ok := m["thumbnails"].([]any); ok && len(thumbs) > 0 {
			if tm, ok := thumbs[0].(map[string]any); ok {
				thumb = firstString(tm, "url")
			} else if ts, ok := thumbs[0].(string); ok {
				thumb = ts
			}
		}
	}

	durSec := firstInt(m, "duration_sec", "durationSec", "durationSeconds", "duration_seconds", "lengthSeconds", "length_seconds", "seconds", "length")
	if durSec == 0 {
		if ms := firstInt(m, "duration_ms", "durationMs"); ms > 0 {
			durSec = ms / 1000
		}
	}
	durText := firstString(m, "duration_min", "duration_text", "durationText", "lengthText", "duration", "time")
	if durText == "" {
		for _, k := range []string{"lengthText", "duration"} {
			if sub, ok := m[k].(map[string]any); ok {
				if txt := firstString(sub, "simpleText", "text"); txt != "" {
					durText = txt
					break
				}
			}
		}
	}
	if durSec == 0 && durText != "" {
		durSec = ParseDuration(durText)
	}
	if durSec == 0 {
		durSec = firstInt(m, "duration")
	}
	if durSec > 0 {
		durText = FormatDuration(durSec)
	} else {
		durText = ""
	}
	link := firstString(m, "url", "link")
	if link == "" && id != "" {
		link = "https://www.youtube.com/watch?v=" + id
	}
	return Track{
		ID:           id,
		Title:        title,
		Artist:       artist,
		DurationSec:  durSec,
		DurationText: durText,
		Thumbnail:    thumb,
		URL:          link,
		Source:       "yuki",
		Platform:     "youtube",
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch val := v.(type) {
		case float64:
			if val > 0 {
				return int(val)
			}
		case int:
			if val > 0 {
				return val
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

var ytIDRegex = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// Service orchestrates Ritesh API and Yuki API concurrently (fastest valid response wins)
// with TTL caching, in-flight deduplication, and bounded download concurrency.
type Service struct {
	ritesh      *RiteshClient
	yuki        *YukiClient
	cache       *Cache
	downloadDir string
	sem         chan struct{}
	logger      *slog.Logger
}

type providerAttempt[T any] struct {
	name string
	fn   func(context.Context) (T, error)
}

type raceResult[T any] struct {
	name string
	val  T
	err  error
}

// raceFirst runs all provider attempts concurrently and returns the first valid result,
// cancelling slower providers immediately. Returns an aggregated error only if every provider fails.
func raceFirst[T any](ctx context.Context, attempts []providerAttempt[T]) (T, error) {
	var zero T
	if len(attempts) == 0 {
		return zero, errors.New("no music API configured")
	}
	if len(attempts) == 1 {
		val, err := attempts[0].fn(ctx)
		if err != nil {
			return zero, fmt.Errorf("%s: %w", attempts[0].name, err)
		}
		return val, nil
	}

	raceCtx, raceCancel := context.WithCancel(ctx)
	ch := make(chan raceResult[T], len(attempts))
	for _, att := range attempts {
		a := att
		go func() {
			v, err := a.fn(raceCtx)
			ch <- raceResult[T]{name: a.name, val: v, err: err}
		}()
	}

	var errs []string
	for i := 0; i < len(attempts); i++ {
		r := <-ch
		if r.err == nil {
			raceCancel()
			return r.val, nil
		}
		errs = append(errs, r.name+": "+r.err.Error())
	}
	raceCancel()
	return zero, errors.New(strings.Join(errs, "; "))
}

// NewService constructs a unified music provider service.
func NewService(
	ritesh *RiteshClient,
	yuki *YukiClient,
	cache *Cache,
	downloadDir string,
	maxConcurrentDownloads int,
	logger *slog.Logger,
) *Service {
	if maxConcurrentDownloads < 1 {
		maxConcurrentDownloads = 4
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		ritesh:      ritesh,
		yuki:        yuki,
		cache:       cache,
		downloadDir: downloadDir,
		sem:         make(chan struct{}, maxConcurrentDownloads),
		logger:      logger,
	}
}

// ResolveQuery resolves a song query, YouTube URL, YouTube playlist URL, or external social URL.
// Search and download race Ritesh and Yuki concurrently: whichever API answers first wins.
func (s *Service) ResolveQuery(ctx context.Context, query string, isVideo bool) ([]Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty music query")
	}

	cacheKey := fmt.Sprintf("resolve:%v:%s", isVideo, strings.ToLower(query))
	if cached, ok := s.cache.GetSearch(cacheKey); ok {
		return cached, nil
	}

	var errs []string

	// Handle playlist URLs via Ritesh /playlist
	if isPlaylistURL(query) && s.ritesh.Enabled() {
		rCtx, rCancel := primarySubContext(ctx, s.yuki.Enabled(), 10*time.Second)
		tracks, err := s.ritesh.Playlist(rCtx, query, 20)
		rCancel()
		if err == nil && len(tracks) > 0 {
			for i := range tracks {
				tracks[i].IsVideo = isVideo
			}
			s.cache.SetSearch(cacheKey, tracks)
			return tracks, nil
		}
		if err != nil {
			errs = append(errs, "ritesh playlist: "+err.Error())
		}
	}

	// Handle non-YouTube external URLs (Instagram, Spotify, SoundCloud, etc.) via Ritesh /api/platform/extract
	if isHTTPURL(query) && ExtractYouTubeID(query) == "" && s.ritesh.Enabled() {
		rCtx, rCancel := primarySubContext(ctx, s.yuki.Enabled(), 10*time.Second)
		tr, err := s.ritesh.ExtractPlatform(rCtx, query)
		rCancel()
		if err == nil && tr != nil {
			if isVideo {
				tr.IsVideo = true
			}
			res := []Track{*tr}
			s.cache.SetSearch(cacheKey, res)
			return res, nil
		}
		if err != nil {
			errs = append(errs, "ritesh extract: "+err.Error())
		}
	}

	// Handle direct YouTube ID or URL
	if vidID := ExtractYouTubeID(query); vidID != "" {
		if tr, err := s.GetTrackDetails(ctx, vidID); err == nil && tr != nil {
			tr.IsVideo = isVideo
			res := []Track{*tr}
			s.cache.SetSearch(cacheKey, res)
			return res, nil
		} else if err != nil {
			errs = append(errs, err.Error())
		}
	}

	// Race Ritesh Search and Yuki Search concurrently — whichever responds first wins.
	if tracks, err := s.Search(ctx, query, 5); err == nil && len(tracks) > 0 {
		for i := range tracks {
			tracks[i].IsVideo = isVideo
			s.cache.SetTrack(tracks[i].ID, &tracks[i])
		}
		s.cache.SetSearch(cacheKey, tracks)
		return tracks, nil
	} else if err != nil {
		errs = append(errs, err.Error())
	}

	if len(errs) == 0 {
		return nil, errors.New("neither RITESH_API_KEY nor YUKI_API_KEY is configured")
	}
	return nil, errors.New(strings.Join(errs, "; "))
}

// GetTrackDetails resolves metadata for a single video ID or URL, racing Ritesh and Yuki concurrently.
func (s *Service) GetTrackDetails(ctx context.Context, idOrURL string) (*Track, error) {
	vidID := ExtractYouTubeID(idOrURL)
	cacheKey := idOrURL
	if vidID != "" {
		cacheKey = vidID
	}
	if cached, ok := s.cache.GetTrack(cacheKey); ok {
		return cached, nil
	}

	var attempts []providerAttempt[*Track]
	if s.ritesh.Enabled() {
		attempts = append(attempts, providerAttempt[*Track]{
			name: "ritesh details",
			fn: func(c context.Context) (*Track, error) {
				tr, err := s.ritesh.Details(c, idOrURL)
				if err == nil && tr == nil {
					return nil, errors.New("empty details")
				}
				return tr, err
			},
		})
	}
	if s.yuki.Enabled() && vidID != "" {
		attempts = append(attempts, providerAttempt[*Track]{
			name: "yuki info",
			fn: func(c context.Context) (*Track, error) {
				tr, err := s.yuki.Info(c, vidID)
				if err == nil && tr == nil {
					return nil, errors.New("empty info")
				}
				return tr, err
			},
		})
	}

	tr, err := raceFirst(ctx, attempts)
	if err != nil {
		return nil, err
	}
	s.cache.SetTrack(cacheKey, tr)
	return tr, nil
}

// Search performs a multi-track search across Ritesh and Yuki concurrently (fastest valid response wins).
func (s *Service) Search(ctx context.Context, query string, limit int) ([]Track, error) {
	key := fmt.Sprintf("search:%d:%s", limit, strings.ToLower(strings.TrimSpace(query)))
	if cached, ok := s.cache.GetSearch(key); ok {
		return cached, nil
	}

	var attempts []providerAttempt[[]Track]
	if s.ritesh.Enabled() {
		attempts = append(attempts, providerAttempt[[]Track]{
			name: "ritesh",
			fn: func(c context.Context) ([]Track, error) {
				tracks, err := s.ritesh.Search(c, query, limit)
				if err == nil && len(tracks) == 0 {
					return nil, errors.New("no tracks returned")
				}
				return tracks, err
			},
		})
	}
	if s.yuki.Enabled() {
		attempts = append(attempts, providerAttempt[[]Track]{
			name: "yuki",
			fn: func(c context.Context) ([]Track, error) {
				tracks, err := s.yuki.Search(c, query, limit)
				if err == nil && len(tracks) == 0 {
					return nil, errors.New("no tracks returned")
				}
				return tracks, err
			},
		})
	}

	tracks, err := raceFirst(ctx, attempts)
	if err != nil {
		return nil, err
	}
	s.cache.SetSearch(key, tracks)
	return tracks, nil
}

func trackFileCacheKey(track *Track, isVideo bool) string {
	if track == nil {
		return ""
	}
	keyID := track.ID
	if keyID == "" {
		keyID = sanitizeFilename(track.URL)
	}
	if keyID == "" {
		keyID = sanitizeFilename(track.Title)
	}
	return fmt.Sprintf("file:%s:%v", keyID, isVideo)
}

// InvalidateFile drops any cached file entry for track so corrupt files aren't reused.
func (s *Service) InvalidateFile(track *Track, isVideo bool) {
	if s == nil || s.cache == nil || track == nil {
		return
	}
	if key := trackFileCacheKey(track, isVideo); key != "" {
		s.cache.EvictFile(key)
	}
}

// DownloadTrack downloads and caches audio or video locally by racing Ritesh and Yuki concurrently
// so whichever API delivers the media first is used immediately.
func (s *Service) DownloadTrack(ctx context.Context, track *Track, isVideo bool) (string, string, error) {
	if track == nil {
		return "", "", errors.New("nil track")
	}
	keyID := track.ID
	if keyID == "" {
		keyID = sanitizeFilename(track.URL)
	}
	if keyID == "" {
		keyID = sanitizeFilename(track.Title)
	}
	cacheKey := fmt.Sprintf("file:%s:%v", keyID, isVideo)
	if cachedPath, ok := s.cache.GetFile(cacheKey); ok {
		return cachedPath, "cache", nil
	}

	// Instant disk cache reuse (even across bot restarts) when a valid downloaded file already exists.
	if safeID := sanitizeFilename(keyID); s.downloadDir != "" && safeID != "" {
		ext := ".mp3"
		if isVideo {
			ext = ".mp4"
		}
		for _, suffix := range []string{ext, "_yuki" + ext} {
			candidate := filepath.Join(s.downloadDir, safeID+suffix)
			if info, err := os.Stat(candidate); err == nil && info.Size() >= 1024 {
				s.cache.SetFile(cacheKey, candidate)
				return candidate, "cache", nil
			}
		}
	}

	return s.cache.DoDownload(ctx, cacheKey, func() (string, string, error) {
		select {
		case s.sem <- struct{}{}:
			defer func() { <-s.sem }()
		case <-ctx.Done():
			return "", "", ctx.Err()
		}

		type dlWinner struct {
			path string
			src  string
		}
		var attempts []providerAttempt[dlWinner]
		if s.ritesh.Enabled() {
			attempts = append(attempts, providerAttempt[dlWinner]{
				name: "ritesh download",
				fn: func(c context.Context) (dlWinner, error) {
					p, err := s.ritesh.DownloadToFile(c, track, isVideo, s.downloadDir)
					if err == nil && p == "" {
						return dlWinner{}, errors.New("empty path")
					}
					return dlWinner{path: p, src: "ritesh"}, err
				},
			})
		}
		if s.yuki.Enabled() && track.ID != "" {
			attempts = append(attempts, providerAttempt[dlWinner]{
				name: "yuki download",
				fn: func(c context.Context) (dlWinner, error) {
					p, err := s.yuki.DownloadToFile(c, track, isVideo, s.downloadDir)
					if err == nil && p == "" {
						return dlWinner{}, errors.New("empty path")
					}
					return dlWinner{path: p, src: "yuki"}, err
				},
			})
		}

		win, err := raceFirst(ctx, attempts)
		if err != nil {
			return "", "", err
		}
		s.cache.SetFile(cacheKey, win.path)
		return win.path, win.src, nil
	})
}

// Lyrics retrieves synced or plain lyrics via Yuki API.
func (s *Service) Lyrics(ctx context.Context, query, title, artist string) (*LyricsResult, error) {
	return s.yuki.Lyrics(ctx, query, title, artist)
}

// HealthCheck reports healthy if either upstream API (Ritesh or Yuki) is available.
func (s *Service) HealthCheck(ctx context.Context) (ok bool, err error) {
	if s.ritesh.Enabled() {
		if err := s.ritesh.Health(ctx); err == nil {
			return true, nil
		}
	}
	if s.yuki.Enabled() {
		if err := s.yuki.Health(ctx); err == nil {
			return true, nil
		} else {
			return false, err
		}
	}
	return false, s.ritesh.Health(ctx)
}

// FindRelatedTrack discovers a similar, unplayed track matching the vibe of seedTrack.
// See FindRelatedTrackAvoiding; this variant only avoids the seed's own artists.
func (s *Service) FindRelatedTrack(
	ctx context.Context,
	seed *Track,
	excludeIDs map[string]struct{},
	excludeTitles map[string]struct{},
) (*Track, error) {
	return s.FindRelatedTrackAvoiding(ctx, seed, excludeIDs, excludeTitles, nil)
}

// FindRelatedTrackAvoiding discovers a similar, unplayed track that matches the mood of seed
// but prefers a DIFFERENT singer than the seed and than avoidArtists (recently played artists).
//
// Order of strategies:
//  1. YouTube Radio Mix (RD<videoID>) via Ritesh /playlist (up to 30 related songs).
//  2. Vibe searches ("songs like <title>", "<title> similar songs", "<title> mood playlist").
//  3. Last resort only: the same artist's hits, when nothing else was found.
//
// Within each strategy candidates by a new artist win; same-artist tracks are used only when a
// strategy has no other unplayed candidate.
func (s *Service) FindRelatedTrackAvoiding(
	ctx context.Context,
	seed *Track,
	excludeIDs map[string]struct{},
	excludeTitles map[string]struct{},
	avoidArtists map[string]struct{},
) (*Track, error) {
	cands, err := s.FindRelatedCandidatesAvoiding(ctx, seed, excludeIDs, excludeTitles, avoidArtists)
	if err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return nil, errors.New("no similar unplayed track found")
	}
	chosen := cands[0]
	return &chosen, nil
}

// FindRelatedCandidatesAvoiding returns an ordered pool of up to 8 unplayed similar tracks
// (preferring new singers first, then short single tracks), running Radio Mix and Vibe Search
// concurrently for fast Autoplay discovery and instant fallback if a track download fails.
func (s *Service) FindRelatedCandidatesAvoiding(
	ctx context.Context,
	seed *Track,
	excludeIDs map[string]struct{},
	excludeTitles map[string]struct{},
	avoidArtists map[string]struct{},
) ([]Track, error) {
	return s.FindRelatedCandidatesForVibe(ctx, seed, nil, excludeIDs, excludeTitles, avoidArtists)
}

// FindRelatedCandidatesForVibe returns ranked Autoplay candidates anchored on sessionVibe
// (falling back to ClassifyVibe(*seed)) while filtering out recently failed and vibe-conflicting tracks.
func (s *Service) FindRelatedCandidatesForVibe(
	ctx context.Context,
	seed *Track,
	sessionVibe *VibeProfile,
	excludeIDs map[string]struct{},
	excludeTitles map[string]struct{},
	avoidArtists map[string]struct{},
) ([]Track, error) {
	return s.FindRelatedCandidatesHinted(ctx, seed, sessionVibe, nil, excludeIDs, excludeTitles, avoidArtists)
}

// AutoplayHints carries extra session signals that make Autoplay feel like a Spotify radio:
// recent earlier tracks (multi-seed radio) and artists the chat keeps coming back to.
type AutoplayHints struct {
	// ExtraSeeds are earlier tracks of the session (newest first), excluding the current seed.
	// Their YouTube Radio Mixes are merged with the seed's mix; songs several mixes agree on rank first.
	ExtraSeeds []Track
	// FavArtists maps normalized artist keys to how often the chat played them on purpose.
	FavArtists map[string]int
}

// FindRelatedCandidatesHinted is FindRelatedCandidatesForVibe plus AutoplayHints (may be nil).
// When the seed's vibe cannot be classified from keywords, the vibe is learned from the
// radio mix itself so unknown singers/languages still get a consistent Autoplay.
func (s *Service) FindRelatedCandidatesHinted(
	ctx context.Context,
	seed *Track,
	sessionVibe *VibeProfile,
	hints *AutoplayHints,
	excludeIDs map[string]struct{},
	excludeTitles map[string]struct{},
	avoidArtists map[string]struct{},
) ([]Track, error) {
	if seed == nil {
		return nil, errors.New("nil seed track")
	}

	seedNorm := NormalizeTitle(seed.Title)
	avoid := make(map[string]struct{}, len(avoidArtists)+2)
	for k := range avoidArtists {
		avoid[k] = struct{}{}
	}
	for _, k := range ArtistKeys(*seed) {
		avoid[k] = struct{}{}
	}

	seedCores := songCoreKeys(*seed)
	seedVibe := ClassifyVibe(*seed)
	if sessionVibe != nil && sessionVibe.Known() {
		seedVibe = *sessionVibe
	}
	// inMix marks tracks from YouTube's own radio mix for the seed: the strongest "similar song"
	// signal available, so they are never rejected by the keyword vibe classifier.
	inMix := make(map[string]struct{})
	// hopped marks tracks found by searching other singers. They have no radio-mix evidence behind
	// them, so they only count when their own title clearly fits the session mood.
	hopped := make(map[string]struct{})
	seedIsCompilation := compilationRe.MatchString(seed.Title)
	seedIsVariant := variantRe.MatchString(seed.Title)
	minDur := 80
	if seedVibe.Genre == "phonk" {
		minDur = 60
	}
	if seed.DurationSec > 0 && seed.DurationSec < minDur {
		minDur = seed.DurationSec - 15
		if minDur < 45 {
			minDur = 45
		}
	}

	excludeReason := func(cand Track) string {
		if cand.ID == "" || cand.ID == seed.ID {
			return "is_seed"
		}
		if _, seen := excludeIDs[cand.ID]; seen {
			return "already_played"
		}
		if cand.DurationSec > 0 && cand.DurationSec < minDur {
			return "too_short"
		}
		if cand.DurationSec > 660 && seed.DurationSec <= 480 {
			return "too_long"
		}
		if promoShortRe.MatchString(cand.Title) {
			return "promo"
		}
		if alwaysJunkRe.MatchString(cand.Title) {
			return "junk_non_studio"
		}
		// Mashups, medleys, jukeboxes and "best of" compilations are never a fresh Autoplay pick
		// (unless the playing track is one itself); same for lofi/slowed/cover style re-uploads.
		if !seedIsCompilation && compilationRe.MatchString(cand.Title) {
			return "compilation"
		}
		if !seedIsVariant && variantRe.MatchString(cand.Title) {
			return "variant_lofi_slowed_cover"
		}
		norm := NormalizeTitle(cand.Title)
		if norm != "" {
			if norm == seedNorm {
				return "same_song"
			}
			// Covers, remixes, slowed/lofi versions of the same song are not a new vibe track.
			for _, core := range seedCores {
				if strings.Contains(norm, core) {
					return "same_song"
				}
			}
			if _, seenTitle := excludeTitles[norm]; seenTitle {
				return "already_played"
			}
		}
		return ""
	}
	// rejects counts why candidates were dropped in the latest ranking pass (for the autoplay log).
	rejects := make(map[string]int)

	sameSinger := func(cand Track) bool {
		for _, k := range ArtistKeys(cand) {
			if _, hit := avoid[k]; hit {
				return true
			}
		}
		return mentionsAnyArtist(cand.Title+" "+cand.Artist, avoid)
	}

	rankCandidates := func(cands []Track) (freshShort []Track, sameShort []Track, longTracks []Track) {
		for i := range cands {
			c := cands[i]
			if why := excludeReason(c); why != "" {
				rejects[why]++
				continue
			}
			c.IsVideo = seed.IsVideo
			// Vibe fit: reject clear genre/mood conflicts when the seed's vibe is known.
			if _, mixed := inMix[c.ID]; shouldRejectCandidate(c, seedVibe, mixed) {
				rejects["mood_genre_conflict"]++
				continue
			}
			if _, isHop := hopped[c.ID]; isHop && !moodFits(c, seedVibe) {
				rejects["hop_mood_mismatch"]++
				continue
			}
			short := c.DurationSec == 0 || c.DurationSec <= 450
			switch {
			case short && !sameSinger(c):
				freshShort = append(freshShort, c)
			case short:
				sameShort = append(sameShort, c)
			default:
				longTracks = append(longTracks, c)
			}
		}
		return freshShort, sameShort, longTracks
	}

	appendUnique := func(dst []Track, seenIDs map[string]struct{}, seenTitles map[string]struct{}, list []Track, limit int) []Track {
		for _, c := range list {
			if len(dst) >= limit {
				break
			}
			if _, dup := seenIDs[c.ID]; dup {
				continue
			}
			norm := NormalizeTitle(c.Title)
			if norm != "" {
				if _, dupT := seenTitles[norm]; dupT {
					continue
				}
				seenTitles[norm] = struct{}{}
			}
			seenIDs[c.ID] = struct{}{}
			dst = append(dst, c)
		}
		return dst
	}

	const maxPool = 8
	cleanTitle := CleanTrackTitle(seed.Title)

	// Run all discovery strategies in parallel: YouTube Radio Mix (RD<id>) plus two vibe searches.
	// As soon as one strategy yields enough fresh-singer tracks we wait only a short grace period
	// for the others (so tracks found by several strategies rank higher) and move on immediately.
	vibeHint := vibeKeywords(seed.Title)
	type stratOut struct {
		idx    int
		tracks []Track
	}
	stratCtx, stratCancel := context.WithCancel(ctx)
	defer stratCancel()
	outCh := make(chan stratOut, 5)
	launched := 0
	if s.ritesh.Enabled() && ytIDRegex.MatchString(seed.ID) {
		launched++
		go func() {
			mixCtx, mixCancel := context.WithTimeout(stratCtx, 7*time.Second)
			defer mixCancel()
			mixURL := fmt.Sprintf("https://www.youtube.com/watch?v=%s&list=RD%s", seed.ID, seed.ID)
			tracks, _ := s.ritesh.Playlist(mixCtx, mixURL, 30)
			outCh <- stratOut{idx: 0, tracks: tracks}
		}()
	}
	// Multi-seed radio: also pull the Radio Mix of up to two earlier session tracks (idx 3, 4).
	if hints != nil && s.ritesh.Enabled() {
		extra := 0
		for _, es := range hints.ExtraSeeds {
			if extra >= 2 {
				break
			}
			if es.ID == seed.ID || !ytIDRegex.MatchString(es.ID) {
				continue
			}
			idx := 3 + extra
			extra++
			launched++
			esID := es.ID
			go func() {
				mixCtx, mixCancel := context.WithTimeout(stratCtx, 7*time.Second)
				defer mixCancel()
				mixURL := fmt.Sprintf("https://www.youtube.com/watch?v=%s&list=RD%s", esID, esID)
				tracks, _ := s.ritesh.Playlist(mixCtx, mixURL, 30)
				outCh <- stratOut{idx: idx, tracks: tracks}
			}()
		}
	}
	peerQueries := PeerArtistQueries(*seed, seedVibe, avoid)
	if cleanTitle != "" || seedVibe.Known() {
		var queries []string
		if vq := pickVibeQuery(seedVibe); vq != "" {
			queries = append(queries, vq)
		}
		if len(peerQueries) > 0 {
			queries = append(queries, peerQueries[0])
		} else if cleanTitle != "" {
			q := strings.TrimSpace(cleanTitle + " " + vibeHint + " official audio song")
			queries = append(queries, q)
		}
		if len(queries) < 2 && cleanTitle != "" {
			q := strings.TrimSpace(cleanTitle + " official song")
			if seedVibe.Genre != "" {
				q = strings.TrimSpace(seedVibe.Genre + " " + moodSearchWords(seedVibe.Mood) + " hit song official")
			}
			queries = append(queries, q)
		}
		for i, q := range queries {
			if i >= 2 || q == "" {
				break
			}
			launched++
			idx, query := i+1, q
			go func() {
				vibeCtx, vibeCancel := context.WithTimeout(stratCtx, 8*time.Second)
				defer vibeCancel()
				tracks, _ := s.Search(vibeCtx, query, 15)
				outCh <- stratOut{idx: idx, tracks: tracks}
			}()
		}
	}

	var strat [5][]Track
	var graceC <-chan time.Time
	mixLaunched := s.ritesh.Enabled() && ytIDRegex.MatchString(seed.ID)
	mixDone := !mixLaunched
	// Never cut off the YouTube Mix (the best similarity signal) just because a quicker
	// search finished first; wait briefly for parallel vibe/peer searches to add consensus votes.
	capC := time.After(5 * time.Second)
collect:
	for got := 0; got < launched; got++ {
		select {
		case r := <-outCh:
			strat[r.idx] = r.tracks
			if r.idx == 0 {
				mixDone = true
			}
			if graceC == nil && mixDone {
				var have []Track
				for _, l := range strat {
					have = append(have, l...)
				}
				if fresh, _, _ := rankCandidates(have); len(fresh) >= 3 {
					graceC = time.After(850 * time.Millisecond)
				}
			}
		case <-graceC:
			break collect
		case <-capC:
			break collect
		case <-ctx.Done():
			break collect
		}
	}
	stratCancel()

	var mixTracks []Track
	for _, i := range []int{0, 3, 4} {
		for _, c := range strat[i] {
			inMix[c.ID] = struct{}{}
		}
		mixTracks = append(mixTracks, strat[i]...)
	}
	// Learn singer names from the data itself (channel/Artist fields of everything found, the
	// session's earlier tracks and the chat's favourites). Label uploads such as "T-Series" only
	// carry the singer inside the title, so these names are what lets us recognise them there.
	var seen []Track
	seen = append(seen, *seed)
	if hints != nil {
		seen = append(seen, hints.ExtraSeeds...)
	}
	for _, list := range strat {
		seen = append(seen, list...)
	}
	learned := learnSingerNames(seen)
	if hints != nil {
		for k := range hints.FavArtists {
			learned[k] = struct{}{}
		}
	}
	// Only guard the current seed song and at most the immediately preceding track against back-to-back
	// label-upload singer repeats, so top hit singers can still re-enter naturally after 2-3 songs.
	recent := []Track{*seed}
	if hints != nil && len(hints.ExtraSeeds) > 0 {
		recent = append(recent, hints.ExtraSeeds[0])
	}
	for _, t := range recent {
		for _, name := range mentionedNames(t.Title+" "+t.Artist, learned) {
			avoid[name] = struct{}{}
		}
	}
	singerKeysOf := func(t Track) []string {
		return append(ArtistKeys(t), mentionedNames(t.Title+" "+t.Artist, learned)...)
	}

	// Unknown singer/language: learn genre and mood from what YouTube's own mix plays around
	// this song, so the vibe filter still keeps Autoplay in the same lane.
	if seedVibe.Genre == "" || seedVibe.Mood == "" {
		if inferred := InferVibeFromTracks(mixTracks); inferred.Known() {
			if seedVibe.Genre == "" {
				seedVibe.Genre = inferred.Genre
			}
			if seedVibe.Mood == "" {
				seedVibe.Mood = inferred.Mood
			}
		}
	}

	// Tracks that several strategies agree on are the strongest vibe matches: rank them first.
	votes := make(map[string]int)
	for _, list := range strat {
		seenInList := make(map[string]struct{}, len(list))
		for _, c := range list {
			if _, dup := seenInList[c.ID]; dup {
				continue
			}
			seenInList[c.ID] = struct{}{}
			votes[c.ID]++
		}
	}
	rankScore := func(t Track) int {
		sc := votes[t.ID] * 14
		if _, mixed := inMix[t.ID]; mixed {
			sc += 40
		}
		if hints != nil && len(hints.FavArtists) > 0 {
			best := 0
			for _, k := range ArtistKeys(t) {
				if w := hints.FavArtists[k]; w > best {
					best = w
				}
			}
			if best > 3 {
				best = 3
			}
			sc += best * 8
		}
		candVibe := ClassifyVibe(t)
		if _, mixed := inMix[t.ID]; !mixed && seedVibe.Mood != "" && candVibe.Mood == "" {
			if candVibe.Genre == "" {
				sc -= 16
			} else {
				sc -= 8
			}
		}
		sc += ScoreCandidateDetails(seedVibe, candVibe, sameTrackArtist(*seed, t)) / 2
		return sc + candidateQualityScore(*seed, t, seedVibe)
	}
	byVotes := func(in []Track) []Track {
		out := append([]Track(nil), in...)
		sort.SliceStable(out, func(i, j int) bool { return rankScore(out[i]) > rankScore(out[j]) })
		// Light variety: among near-equal top picks, start with a random one.
		n := 0
		for n < len(out) && n < 3 && rankScore(out[0])-rankScore(out[n]) <= 8 {
			n++
		}
		if n > 1 {
			k := rand.IntN(n)
			out[0], out[k] = out[k], out[0]
		}
		return out
	}

	var allTracks []Track
	for _, list := range strat {
		allTracks = append(allTracks, list...)
	}
	rejects = make(map[string]int)
	fAll, sAll, lAll := rankCandidates(allTracks)
	// Radio mixes of one song are mostly that singer's own songs. When too few other singers are on
	// offer, hop to peer artists and verified singers of the same lane instead of replaying one singer.
	if len(fAll) < 4 && ctx.Err() == nil {
		var names []string
		for k := range learned {
			if _, bad := avoid[k]; !bad && len(k) >= 4 && !mentionsAnyArtist(k, avoid) {
				names = append(names, k)
			}
		}
		peerHopQueries := PeerArtistQueries(*seed, seedVibe, avoid)
		if hop := s.singerHopTracks(ctx, peerHopQueries, names, seedVibe); len(hop) > 0 {
			for _, h := range hop {
				hopped[h.ID] = struct{}{}
			}
			allTracks = append(allTracks, hop...)
			rejects = make(map[string]int)
			fAll, sAll, lAll = rankCandidates(allTracks)
		}
	}
	f1, s1, l1 := diversifySingers(byVotes(fAll), singerKeysOf), diversifySingers(byVotes(sAll), singerKeysOf), byVotes(lAll)

	out := make([]Track, 0, maxPool)
	seenIDs := make(map[string]struct{}, maxPool)
	seenTitles := make(map[string]struct{}, maxPool)
	out = appendUnique(out, seenIDs, seenTitles, f1, maxPool)
	if len(out) > 0 {
		// Append secondary ranked tracks so callers have fallback candidates ready if download fails.
		out = appendUnique(out, seenIDs, seenTitles, s1, maxPool)
		out = appendUnique(out, seenIDs, seenTitles, l1, maxPool)
		picks := make([]string, 0, 5)
		for i := 0; i < len(out) && i < 5; i++ {
			_, mixed := inMix[out[i].ID]
			_, hop := hopped[out[i].ID]
			picks = append(picks, fmt.Sprintf("%s [singers=%v mix=%t hop=%t votes=%d]",
				out[i].Title, singerKeysOf(out[i]), mixed, hop, votes[out[i].ID]))
		}
		slog.Info("autoplay candidates",
			"seed", seed.Title,
			"genre", seedVibe.Genre, "mood", seedVibe.Mood,
			"found", len(allTracks), "from_mix", len(mixTracks), "hopped", len(hopped),
			"other_singer", len(fAll), "same_singer", len(sAll),
			"avoided_singers", len(avoid), "rejected", rejects, "top_picks", picks)
		return out, nil
	}
	slog.Warn("autoplay found no other-singer candidates",
		"seed", seed.Title, "genre", seedVibe.Genre, "mood", seedVibe.Mood,
		"found", len(allTracks), "same_singer", len(sAll), "rejected", rejects)

	// Only run extra fallback queries if both primary parallel strategies found zero new-artist short tracks.
	var backup []Track
	backup = append(backup, s1...)
	backup = append(backup, l1...)

	if ctx.Err() == nil {
		var fbQueries []string
		for _, q := range VibeQueries(seedVibe) {
			if len(fbQueries) < 2 {
				fbQueries = append(fbQueries, q)
			}
		}
		if len(fbQueries) == 0 && cleanTitle != "" {
			fbQueries = []string{cleanTitle + " official song", cleanTitle + " official audio"}
		}
		for _, q := range fbQueries {
			if ctx.Err() != nil {
				break
			}
			qCtx, qCancel := context.WithTimeout(ctx, 7*time.Second)
			tracks, err := s.Search(qCtx, q, 15)
			qCancel()
			if err != nil || len(tracks) == 0 {
				continue
			}
			f, same, longT := rankCandidates(tracks)
			out = appendUnique(out, seenIDs, seenTitles, f, maxPool)
			backup = append(backup, same...)
			backup = append(backup, longT...)
			if len(out) > 0 {
				out = appendUnique(out, seenIDs, seenTitles, backup, maxPool)
				return out, nil
			}
		}
	}

	if len(backup) > 0 {
		out = appendUnique(out, seenIDs, seenTitles, backup, maxPool)
		if len(out) > 0 {
			return out, nil
		}
	}

	artist := strings.TrimSpace(seed.Artist)
	if artist != "" && !strings.EqualFold(artist, "youtube") && !strings.Contains(strings.ToLower(artist), "various") && ctx.Err() == nil {
		aCtx, aCancel := context.WithTimeout(ctx, 7*time.Second)
		tracks, err := s.Search(aCtx, artist+" hit songs", 10)
		aCancel()
		if err == nil {
			f, same, longT := rankCandidates(tracks)
			out = appendUnique(out, seenIDs, seenTitles, f, maxPool)
			out = appendUnique(out, seenIDs, seenTitles, same, maxPool)
			out = appendUnique(out, seenIDs, seenTitles, longT, maxPool)
			if len(out) > 0 {
				return out, nil
			}
		}
	}

	return nil, errors.New("no similar unplayed track found")
}

var artistSplitRe = regexp.MustCompile(`(?i)\s*(?:,|&|\bfeat\.?\b|\bft\.?\b|\bx\b|\band\b)\s*`)

// titleSingerRe finds singers credited inside a title: "feat. X", "ft X", "by X", "sung by X".
var titleSingerRe = regexp.MustCompile(`(?i)\b(?:feat\.?|ft\.?|sung\s+by|singer\s*[:\-]|by)\s+([^\(\)\[\]\|\-–—]+)`)

// labelWords marks channel/label names that are not singers (so Autoplay never "avoids" a whole label).
var labelWords = []string{
	"t-series", "t series", "tseries", "zee music", "sony music", "saregama", "tips official", "tips music",
	"speed records", "white hill", "desi melodies", "timeless", "lyrical", "official", "records", "music company",
	"entertainment", "films", "studios", "channel", "network", "label", "vevo", "topic", "youtube", "various",
	"gaana", "jiosaavn", "wynk", "lofi", "slowed", "reverb",
}

func isLabelKey(key string) bool {
	for _, w := range labelWords {
		if strings.Contains(key, w) {
			return true
		}
	}
	return strings.HasSuffix(key, " music") || strings.HasSuffix(key, " records")
}

// ArtistKeys returns normalized singer names for a track, used to keep Autoplay varied.
// It reads the Artist field (ignoring label/channel names like "T-Series") and common YouTube
// title patterns such as "Artist - Song", "Song | Singers", "Song (feat. X)" and "Song by X".
func ArtistKeys(t Track) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		for _, part := range artistSplitRe.Split(raw, -1) {
			key := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(part), "- Topic")))
			key = strings.TrimSpace(strings.TrimSuffix(key, "vevo"))
			key = strings.Trim(key, " .,:;-–—()[]{}\"'")
			if len(key) < 3 || isLabelKey(key) || isNoiseSingerKey(key) {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, key)
		}
	}
	add(t.Artist)
	if i := strings.Index(t.Title, " - "); i > 0 {
		add(t.Title[:i])
	}
	if strings.Contains(t.Title, "|") {
		segs := strings.Split(t.Title, "|")
		for _, seg := range segs[1:] {
			add(bracketNoiseRe.ReplaceAllString(seg, " "))
		}
	}
	for _, m := range titleSingerRe.FindAllStringSubmatch(t.Title, -1) {
		add(m[1])
	}
	return out
}

func sameTrackArtist(a, b Track) bool {
	ak := ArtistKeys(a)
	if len(ak) == 0 {
		return false
	}
	bk := ArtistKeys(b)
	for _, x := range ak {
		for _, y := range bk {
			if x == y {
				return true
			}
		}
	}
	return false
}

// songCoreKeys returns normalized song-name fragments of a track (primary title stripped of
// artist credits and trailing release-year/SEO words), used to reject alternate uploads or
// lyrical/remix duplicates of the same song without falsely matching generic SEO segments.
func alphaNumWords(raw string) []string {
	clean := CleanTrackTitle(raw)
	if clean == "" {
		clean = raw
	}
	return strings.FieldsFunc(strings.ToLower(clean), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func songCoreKeys(t Track) []string {
	var artistWords = make(map[string]struct{})
	for _, k := range ArtistKeys(t) {
		words := alphaNumWords(k)
		for _, w := range words {
			if len(w) >= 2 || len(words) > 1 {
				artistWords[w] = struct{}{}
			}
		}
	}
	noiseWords := map[string]struct{}{
		"full": {}, "official": {}, "video": {}, "audio": {}, "song": {}, "songs": {},
		"lyrics": {}, "lyrical": {}, "new": {}, "latest": {}, "hd": {}, "4k": {}, "8k": {},
		"punjabi": {}, "hindi": {}, "haryanvi": {}, "bollywood": {}, "music": {}, "track": {},
		"ft": {}, "feat": {}, "by": {}, "the": {},
	}
	stripSeg := func(raw string) string {
		words := alphaNumWords(raw)
		var kept []string
		for _, w := range words {
			if len(w) == 4 && (strings.HasPrefix(w, "20") || strings.HasPrefix(w, "19")) {
				continue
			}
			if _, isArt := artistWords[w]; isArt {
				continue
			}
			if _, isNoise := noiseWords[w]; isNoise {
				continue
			}
			kept = append(kept, w)
		}
		return strings.Join(kept, "")
	}

	var out []string
	seen := map[string]struct{}{}
	segs := strings.FieldsFunc(CleanTrackTitle(t.Title), func(r rune) bool { return r == '-' || r == '–' || r == '—' || r == '|' })
	limit := len(segs)
	if limit > 2 {
		limit = 2
	}
	for i := 0; i < limit; i++ {
		if n := stripSeg(segs[i]); len(n) >= 5 {
			if _, dup := seen[n]; !dup {
				seen[n] = struct{}{}
				out = append(out, n)
			}
		}
	}
	return out
}

var promoShortRe = regexp.MustCompile(`(?i)(?:^|\s)#[a-z0-9_]+|\b(?:album\s+aa\s+g(?:yi|ayi)|out\s+now|first\s+look|official\s+(?:teaser|trailer|promo)|announcement)\b`)

var alwaysJunkRe = regexp.MustCompile(`(?i)\b(reaction|reacts?\s+to|review|explained|breakdown|roast|podcast|interview|vlog|episode|ep\.?\s*\d+|full\s+movie|movie\s+scene|comedy\s+scene|dialogue|audiobook|stand\s*up|whatsapp\s+status|status\s+video|ringtone|caller\s+tune|tutorial|guitar\s+lesson|piano\s+lesson|chords|how\s+to\s+play|dance\s+cover|choreography|making\s+of|behind\s+the\s+scenes|ai\s+cover|ai\s+version|karaoke|backing\s+track|8d|16d|32d|bass[\s-]?boosted|earrape|chipmunk|male\s+version|female\s+version|dj\s+hard|vibration\s+mix|dholki\s+mix|teaser|trailer|first\s+look|snippet|unreleased\s+leak|looped)\b`)

var compilationRe = regexp.MustCompile(`(?i)\b(mash[\s-]?ups?|medley|juke[\s-]?box|non[\s-]?stop|mega[\s-]?mix|best of|top\s*\d+|collection|all songs|hits|playlist|compilation|full album|\d+\s*songs|\d+\s*hours?|mix tape|mixtape|vol(?:ume)?\.?\s*\d+)\b`)

var variantRe = regexp.MustCompile(`(?i)\b(slowed|reverb|sped[\s-]?up|nightcore|8d|16d|32d|lo[\s-]?fi|cover|reprise|unplugged|live\s+performance|live\s+concert|concert|stage\s+show|karaoke|instrumental|bgm|type\s+beat|bass[\s-]?boosted|ringtone|status)\b`)

var vibeWords = []string{
	"lofi", "slowed", "reverb", "sad", "romantic", "love", "party", "punjabi", "haryanvi", "bhojpuri",
	"hindi", "english", "tamil", "telugu", "bengali", "marathi", "remix", "acoustic", "rap", "hip hop",
	"edm", "bollywood", "devotional", "bhajan", "sufi", "ghazal", "instrumental", "workout", "chill",
}

// vibeKeywords extracts genre/mood/language hints from a title to steer vibe searches.
func vibeKeywords(title string) string {
	low := strings.ToLower(title)
	var hits []string
	for _, w := range vibeWords {
		if strings.Contains(low, w) {
			hits = append(hits, w)
			if len(hits) == 2 {
				break
			}
		}
	}
	return strings.Join(hits, " ")
}

// ExtractYouTubeID extracts an 11-character YouTube video ID from IDs or URLs.
func ExtractYouTubeID(input string) string {
	input = strings.TrimSpace(input)
	if ytIDRegex.MatchString(input) {
		return input
	}
	u, err := url.Parse(input)
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
	switch host {
	case "youtu.be":
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) > 0 && ytIDRegex.MatchString(parts[0]) {
			return parts[0]
		}
	case "youtube.com", "m.youtube.com", "music.youtube.com":
		if v := u.Query().Get("v"); ytIDRegex.MatchString(v) {
			return v
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 2 && (parts[0] == "shorts" || parts[0] == "embed" || parts[0] == "live") {
			if ytIDRegex.MatchString(parts[1]) {
				return parts[1]
			}
		}
	}
	return ""
}

func primarySubContext(ctx context.Context, hasFallback bool, capDur time.Duration) (context.Context, context.CancelFunc) {
	if !hasFallback || capDur <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, capDur)
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func isPlaylistURL(s string) bool {
	if !isHTTPURL(s) {
		return false
	}
	lower := strings.ToLower(s)
	return strings.Contains(lower, "list=") ||
		strings.Contains(lower, "/playlist") ||
		strings.Contains(lower, "open.spotify.com/playlist/") ||
		strings.Contains(lower, "open.spotify.com/album/")
}

// singerNoiseWords are SEO words that sometimes get mistaken for a singer name.
var singerNoiseWords = map[string]struct{}{
	"latest": {}, "song": {}, "songs": {}, "official": {}, "video": {}, "videos": {}, "audio": {},
	"lyrics": {}, "lyrical": {}, "new": {}, "hit": {}, "hits": {}, "punjabi": {}, "hindi": {},
	"haryanvi": {}, "bollywood": {}, "full": {}, "hd": {}, "music": {}, "presents": {}, "released": {},
	"trending": {}, "viral": {}, "version": {}, "remix": {}, "jukebox": {}, "reels": {}, "status": {},
	"movie": {}, "film": {}, "album": {}, "single": {}, "live": {}, "teaser": {}, "trailer": {},
	"romantic": {}, "sad": {}, "love": {}, "bhojpuri": {}, "tamil": {}, "telugu": {}, "english": {},
}

// normalizeLetters lowercases s and turns everything that is not a letter or digit into one space.
func normalizeLetters(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
			continue
		}
		if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// isNoiseSingerKey reports keys that are SEO text rather than a singer ("latest punjabi songs 2023").
func isNoiseSingerKey(key string) bool {
	words := strings.Fields(normalizeLetters(key))
	if len(words) == 0 || len(words) > 4 {
		return true
	}
	for _, w := range words {
		if _, bad := singerNoiseWords[w]; bad {
			return true
		}
		digits := 0
		for _, r := range w {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		if digits >= 3 {
			return true
		}
	}
	return false
}

// learnSingerNames collects singer names from the Artist/channel field of tracks. Label channels
// (T-Series, Sony Music ...) and SEO text are skipped, so what remains are real singers/artists.
func learnSingerNames(tracks []Track) map[string]struct{} {
	out := make(map[string]struct{})
	for _, t := range tracks {
		if t.Artist == "" {
			continue
		}
		for _, k := range ArtistKeys(Track{Artist: t.Artist}) {
			if len(k) >= 4 {
				out[k] = struct{}{}
			}
		}
	}
	return out
}

// mentionedNames returns the names that appear in text as whole words.
func mentionedNames(text string, names map[string]struct{}) []string {
	if len(names) == 0 {
		return nil
	}
	padded := " " + normalizeLetters(text) + " "
	var out []string
	for k := range names {
		nk := normalizeLetters(k)
		if len(nk) >= 4 && strings.Contains(padded, " "+nk+" ") {
			out = append(out, k)
		}
	}
	return out
}

// mentionsAnyArtist reports whether text names any of the given singer keys as whole words.
func mentionsAnyArtist(text string, keys map[string]struct{}) bool {
	return len(mentionedNames(text, keys)) > 0
}

// diversifySingers keeps the order but moves repeated singers behind the first song of each singer,
// so the front of the Autoplay pool offers as many different singers as possible.
func diversifySingers(in []Track, keysOf func(Track) []string) []Track {
	seen := make(map[string]struct{})
	first := make([]Track, 0, len(in))
	var rest []Track
	for _, t := range in {
		keys := keysOf(t)
		dup := false
		for _, k := range keys {
			if _, hit := seen[k]; hit {
				dup = true
				break
			}
		}
		if dup {
			rest = append(rest, t)
			continue
		}
		for _, k := range keys {
			seen[k] = struct{}{}
		}
		first = append(first, t)
	}
	return append(first, rest...)
}

// moodSearchWords turns a session mood into words that steer a YouTube search.
func moodSearchWords(mood string) string {
	switch mood {
	case "romantic":
		return "romantic love"
	case "sad", "emotional":
		return mood
	case "soft", "chill", "peaceful", "dreamy", "party", "energetic", "devotional":
		return mood
	}
	return ""
}

// moodFits reports whether a hopped search result matches the session's mood/genre without drifting.
func moodFits(cand Track, seed VibeProfile) bool {
	cv := ClassifyVibe(cand)
	if seed.Mood == "" {
		if seed.Genre == "" {
			return true
		}
		if cv.Genre != "" && cv.Genre != seed.Genre && !relatedGenres(seed.Genre, cv.Genre) {
			return false
		}
		return true
	}
	if cv.Mood == "" {
		// Allow an unmooded track from a trusted official channel ONLY if it stays inside the exact genre.
		return seed.Genre != "" && cv.Genre == seed.Genre && candidateQualityScore(Track{}, cand, seed) >= 18
	}
	if cv.Mood != seed.Mood && !compatibleMoods(seed.Mood, cv.Mood) {
		return false
	}
	diff := cv.Energy - seed.Energy
	return diff >= -1 && diff <= 1
}

// singerHopTracks searches curated peer-artist queries and verified singers seen in the session
// (in the session's mood) so Autoplay stays varied without drifting into obscure uploads.
func (s *Service) singerHopTracks(ctx context.Context, peerQueries []string, names []string, vibe VibeProfile) []Track {
	rand.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	moodWords := moodSearchWords(vibe.Mood)
	var queries []string
	seenQ := make(map[string]struct{})
	addQ := func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		low := strings.ToLower(q)
		if _, dup := seenQ[low]; dup || len(queries) >= 3 {
			return
		}
		seenQ[low] = struct{}{}
		queries = append(queries, q)
	}
	for _, pq := range peerQueries {
		addQ(pq)
	}
	for i := 0; i < len(names) && len(queries) < 3; i++ {
		addQ(strings.TrimSpace(names[i] + " " + moodWords + " song official audio"))
	}
	if vibe.Genre != "" && len(queries) < 3 {
		for _, q := range VibeQueries(vibe) {
			addQ(q)
		}
	}
	if len(queries) == 0 {
		return nil
	}
	results := make([][]Track, len(queries))
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			qCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			tracks, _ := s.Search(qCtx, q, 8)
			results[i] = tracks
		}()
	}
	wg.Wait()
	var out []Track
	for _, list := range results {
		out = append(out, list...)
	}
	return out
}
