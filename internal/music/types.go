package music

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	bracketNoiseRe = regexp.MustCompile(`[\(\[\{][^\)\]\}]*[\)\]\}]`)
	suffixNoiseRe  = regexp.MustCompile(`(?i)\b(official\s*(music\s*)?video|official\s*audio|lyric(al|s)?\s*(video)?|full\s*song|full\s*video|hd|4k|8k|audio\s*only|video\s*song|music\s*video|visualizer|prod\.?\s*by)\b`)
	multiSpaceRe   = regexp.MustCompile(`\s+`)
	ytIDThumbRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
)

// Track represents normalized metadata and media locations for a song or video.
type Track struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	DurationSec  int    `json:"duration_sec"`
	DurationText string `json:"duration_text"`
	Thumbnail    string `json:"thumbnail"`
	URL          string `json:"url"`
	Source       string `json:"source"`   // "ritesh" or "yuki"
	Platform     string `json:"platform"` // "youtube", "instagram", etc.
	IsVideo      bool   `json:"is_video"`
	DirectURL    string `json:"direct_url,omitempty"`
	LocalPath    string `json:"local_path,omitempty"`
}

// LyricsResult holds lyrics returned by the Yuki lyrics endpoint.
type LyricsResult struct {
	Title  string
	Artist string
	Lyrics string
	Synced bool
}

// EnsureThumbnail fills Track.Thumbnail with a reliable YouTube artwork URL when the
// upstream API left it empty or returned a dead maxresdefault link.
// Prefer hqdefault (almost always present) over maxresdefault (often 404).
func EnsureThumbnail(tr *Track) {
	if tr == nil {
		return
	}
	thumb := strings.TrimSpace(tr.Thumbnail)
	if thumb != "" {
		// Normalize common broken maxresdefault → hqdefault so OpenRichPhoto/fetch succeed more often.
		if strings.Contains(thumb, "i.ytimg.com/vi/") && strings.Contains(thumb, "maxresdefault") {
			tr.Thumbnail = strings.Replace(thumb, "maxresdefault.jpg", "hqdefault.jpg", 1)
			tr.Thumbnail = strings.Replace(tr.Thumbnail, "maxresdefault.webp", "hqdefault.jpg", 1)
		}
		return
	}
	id := strings.TrimSpace(tr.ID)
	if !ytIDThumbRe.MatchString(id) {
		if u := strings.TrimSpace(tr.URL); u != "" {
			if idx := strings.Index(u, "v="); idx >= 0 {
				cand := u[idx+2:]
				if amp := strings.IndexAny(cand, "&?#"); amp >= 0 {
					cand = cand[:amp]
				}
				if ytIDThumbRe.MatchString(cand) {
					id = cand
				}
			} else if strings.Contains(u, "youtu.be/") {
				parts := strings.Split(strings.TrimPrefix(u[strings.Index(u, "youtu.be/")+9:], "/"), "?")
				if len(parts) > 0 && ytIDThumbRe.MatchString(parts[0]) {
					id = parts[0]
				}
			}
		}
	}
	if ytIDThumbRe.MatchString(id) {
		tr.Thumbnail = fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", id)
	}
}

// CleanTrackTitle strips noisy YouTube suffixes like "(Official Video)" or "[Lyrics]".
func CleanTrackTitle(raw string) string {
	s := bracketNoiseRe.ReplaceAllString(raw, " ")
	s = suffixNoiseRe.ReplaceAllString(s, " ")
	if idx := strings.Index(s, "|"); idx > 4 {
		s = s[:idx]
	}
	s = multiSpaceRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return strings.Trim(s, " -–—|:")
}

// NormalizeTitle produces a canonical lowercase key for deduplicating different uploads of the same song.
func NormalizeTitle(raw string) string {
	clean := CleanTrackTitle(raw)
	if clean == "" {
		clean = raw
	}
	var b strings.Builder
	for _, r := range strings.ToLower(clean) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ParseDuration converts strings like "3:33", "1:02:10", "PT3M45S", or numeric seconds to integer seconds.
func ParseDuration(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if strings.HasPrefix(raw, "PT") || strings.HasPrefix(raw, "pt") {
		if secs := parseISODuration(raw); secs > 0 {
			return secs
		}
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		return secs
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil && f > 0 {
		return int(f)
	}
	parts := strings.Split(raw, ":")
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

func parseISODuration(raw string) int {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if !strings.HasPrefix(upper, "PT") {
		return 0
	}
	upper = strings.TrimPrefix(upper, "PT")
	var total, cur int
	hasUnit := false
	for _, r := range upper {
		if r >= '0' && r <= '9' {
			cur = cur*10 + int(r-'0')
			continue
		}
		switch r {
		case 'H':
			total += cur * 3600
			hasUnit = true
		case 'M':
			total += cur * 60
			hasUnit = true
		case 'S':
			total += cur
			hasUnit = true
		}
		cur = 0
	}
	if !hasUnit {
		return 0
	}
	return total
}

// FormatDuration formats integer seconds as MM:SS or H:MM:SS.
func FormatDuration(sec int) string {
	if sec <= 0 {
		return "0:00"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
